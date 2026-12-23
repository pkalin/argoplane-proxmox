// Package proxmox is a read-only client for the few Proxmox VE API calls the
// Proxmox tab needs. It only ever sends GET requests, so a token with more
// rights than VM.Audit still cannot change anything through this backend.
package proxmox

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound means the token cannot see a VM with the requested ID. Proxmox
// hides VMs the token has no VM.Audit on, so "missing" and "not allowed" look
// the same from here.
var ErrNotFound = errors.New("vm not visible to this token")

// maxBody bounds a response body. The largest call, /cluster/resources, is a
// few hundred bytes per VM.
const maxBody = 4 << 20

// maxCalls is how many calls to Proxmox may run at once. Others wait for a free
// slot until the deadline of their request.
const maxCalls = 10

var validNode = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)

// Client talks to one Proxmox VE API endpoint with an API token.
type Client struct {
	base *url.URL
	auth string
	http *http.Client
	// slots bounds the calls to Proxmox over all requests and users.
	slots chan struct{}
}

// Config holds what New needs. TokenID is "user@realm!name"; TokenSecret is
// the UUID Proxmox printed when the token was made.
type Config struct {
	URL         string
	TokenID     string
	TokenSecret string
	// RootCAs verifies the API certificate. Nil means the system roots.
	RootCAs *x509.CertPool
	Timeout time.Duration
}

// New returns a client for an https:// Proxmox API URL such as
// https://pve.example:8006. There is no option to skip TLS verification.
func New(cfg Config) (*Client, error) {
	u, err := url.Parse(strings.TrimSuffix(cfg.URL, "/"))
	if err != nil {
		return nil, fmt.Errorf("parse proxmox url: %w", err)
	}
	if u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("proxmox url must be https://host[:port], got %q", cfg.URL)
	}
	u.Path = strings.TrimSuffix(u.Path, "/api2/json")
	if !strings.Contains(cfg.TokenID, "!") || cfg.TokenSecret == "" {
		return nil, errors.New("proxmox token id must be user@realm!name and the secret must be set")
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = maxCalls
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: cfg.RootCAs}
	return &Client{
		base:  u,
		slots: make(chan struct{}, maxCalls),
		auth:  "PVEAPIToken=" + cfg.TokenID + "=" + cfg.TokenSecret,
		http: &http.Client{
			Timeout:   timeout,
			Transport: transport,
			// Never follow a redirect: it would carry the token to another URL.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// get sends one GET to /api2/json/<p> and decodes the "data" member into out.
func (c *Client) get(ctx context.Context, p string, query url.Values, out any) error {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return fmt.Errorf("proxmox GET %s: wait for a free slot: %w", p, ctx.Err())
	}
	u := *c.base
	u.Path = u.Path + "/api2/json/" + p
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", c.auth)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("proxmox GET %s: %w", p, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return fmt.Errorf("proxmox GET %s: read body: %w", p, err)
	}
	if resp.StatusCode == http.StatusForbidden {
		// Usually a missing ACL on the pool that holds the VM. The caller still sees
		// "not visible", but the operator gets a line to act on.
		slog.Warn("proxmox refused a read with 403; check the token's ACL", "path", p)
		return ErrNotFound
	}
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		// The body can echo request details; keep only the status.
		return fmt.Errorf("proxmox GET %s: status %d", p, resp.StatusCode)
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return fmt.Errorf("proxmox GET %s: decode: %w", p, err)
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		// A 200 without data is a malformed answer, not a missing VM.
		return fmt.Errorf("proxmox GET %s: decode: response has no data", p)
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("proxmox GET %s: decode data: %w", p, err)
	}
	return nil
}

// Resource is one row of /cluster/resources?type=vm.
type Resource struct {
	ID       string  `json:"id"`
	VMID     int     `json:"vmid"`
	Name     string  `json:"name"`
	Node     string  `json:"node"`
	Type     string  `json:"type"`
	Status   string  `json:"status"`
	Pool     string  `json:"pool"`
	Tags     string  `json:"tags"`
	Template int     `json:"template"`
	MaxCPU   float64 `json:"maxcpu"`
	MaxMem   int64   `json:"maxmem"`
	MaxDisk  int64   `json:"maxdisk"`
	CPU      float64 `json:"cpu"`
	Mem      int64   `json:"mem"`
	Uptime   int64   `json:"uptime"`
	Lock     string  `json:"lock"`
}

// Live returns the state in a row as VMStatus would. A row has one status where
// VMStatus has two: for a VM with a running process it is the state inside QEMU,
// such as "paused". It is nil when Proxmox has no current state, as for a VM on
// a node that stopped reporting.
func (r *Resource) Live() *Status {
	s := &Status{Status: r.Status, QMPStatus: r.Status, Name: r.Name, CPUs: r.MaxCPU, CPU: r.CPU,
		MaxMem: r.MaxMem, Mem: r.Mem, Uptime: r.Uptime, Lock: r.Lock}
	switch r.Status {
	case "running", "stopped":
	case "", "unknown":
		return nil
	default:
		s.Status = "running"
	}
	return s
}

// VMs returns every VM and container the token can see, one call for the
// whole Proxmox cluster.
func (c *Client) VMs(ctx context.Context) ([]Resource, error) {
	var rows []Resource
	if err := c.get(ctx, "cluster/resources", url.Values{"type": {"vm"}}, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// FindVM returns the cluster-wide entry for a QEMU VM, which says which node
// runs it now. The node in the ProxmoxMachine status can be stale after a
// migration, so the backend asks Proxmox instead.
func (c *Client) FindVM(ctx context.Context, vmid int) (*Resource, error) {
	if vmid <= 0 {
		return nil, fmt.Errorf("invalid vmid %d", vmid)
	}
	rows, err := c.VMs(ctx)
	if err != nil {
		return nil, err
	}
	return Lookup(rows, vmid)
}

// Lookup returns the QEMU VM with the given ID from a VMs result, or
// ErrNotFound.
func Lookup(rows []Resource, vmid int) (*Resource, error) {
	for i := range rows {
		if rows[i].VMID == vmid && rows[i].Type == "qemu" {
			return &rows[i], nil
		}
	}
	return nil, ErrNotFound
}

// Status is /nodes/<node>/qemu/<vmid>/status/current.
type Status struct {
	Status    string  `json:"status"`
	QMPStatus string  `json:"qmpstatus"`
	Name      string  `json:"name"`
	CPUs      float64 `json:"cpus"`
	CPU       float64 `json:"cpu"`
	MaxMem    int64   `json:"maxmem"`
	Mem       int64   `json:"mem"`
	Uptime    int64   `json:"uptime"`
	Lock      string  `json:"lock"`
	Agent     int     `json:"agent"`
}

// VMStatus reads the live state of a VM on a node.
func (c *Client) VMStatus(ctx context.Context, node string, vmid int) (*Status, error) {
	if !validNode.MatchString(node) || vmid <= 0 {
		return nil, fmt.Errorf("invalid node %q or vmid %d", node, vmid)
	}
	var s Status
	if err := c.get(ctx, "nodes/"+node+"/qemu/"+strconv.Itoa(vmid)+"/status/current", nil, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// VMConfig reads the current configuration of a VM. Values are kept as raw
// JSON scalars, because Proxmox returns some numbers as strings.
func (c *Client) VMConfig(ctx context.Context, node string, vmid int) (map[string]any, error) {
	if !validNode.MatchString(node) || vmid <= 0 {
		return nil, fmt.Errorf("invalid node %q or vmid %d", node, vmid)
	}
	cfg := map[string]any{}
	if err := c.get(ctx, "nodes/"+node+"/qemu/"+strconv.Itoa(vmid)+"/config", nil, &cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
