package proxmox

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	pool := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	c, err := New(Config{URL: srv.URL + "/api2/json", TokenID: "argoplane@pve!argoplane", TokenSecret: "s3cret", RootCAs: pool})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewRejectsPlainHTTPAndBadToken(t *testing.T) {
	if _, err := New(Config{URL: "http://pve:8006", TokenID: "a@pve!b", TokenSecret: "x"}); err == nil {
		t.Error("http URL accepted")
	}
	if _, err := New(Config{URL: "https://pve:8006", TokenID: "a@pve", TokenSecret: "x"}); err == nil {
		t.Error("token id without ! accepted")
	}
	if _, err := New(Config{URL: "https://pve:8006", TokenID: "a@pve!b"}); err == nil {
		t.Error("empty secret accepted")
	}
}

func TestOnlyGETWithTokenHeader(t *testing.T) {
	var calls []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		if r.Method != http.MethodGet {
			t.Errorf("method %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "PVEAPIToken=argoplane@pve!argoplane=s3cret" {
			t.Errorf("authorization header %q", got)
		}
		switch r.URL.Path {
		case "/api2/json/cluster/resources":
			w.Write([]byte(`{"data":[{"id":"lxc/105","vmid":105,"type":"lxc","node":"node3"},{"id":"qemu/105","vmid":105,"type":"qemu","node":"node2","name":"w1","status":"running","pool":"k8s"}]}`))
		case "/api2/json/nodes/node2/qemu/105/status/current":
			w.Write([]byte(`{"data":{"status":"running","qmpstatus":"running","cpus":4,"cpu":0.25,"maxmem":8589934592,"mem":4294967296,"uptime":3600}}`))
		case "/api2/json/nodes/node2/qemu/105/config":
			w.Write([]byte(`{"data":{"cores":"4","sockets":1,"scsi0":"local-lvm:vm-105-disk-0,size=40G"}}`))
		default:
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()
	res, err := c.FindVM(ctx, 105)
	if err != nil || res.Node != "node2" || res.Type != "qemu" {
		t.Fatalf("FindVM = %+v, %v", res, err)
	}
	st, err := c.VMStatus(ctx, "node2", 105)
	if err != nil || st.MaxMem != 8589934592 || st.CPUs != 4 {
		t.Fatalf("VMStatus = %+v, %v", st, err)
	}
	cfg, err := c.VMConfig(ctx, "node2", 105)
	if err != nil || Int(cfg, "cores", 0) != 4 {
		t.Fatalf("VMConfig = %+v, %v", cfg, err)
	}
	if _, err := c.FindVM(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("FindVM(999) err = %v, want ErrNotFound", err)
	}
	if len(calls) != 4 || !strings.Contains(calls[0], "type=vm") {
		t.Errorf("calls = %v", calls)
	}
}

func TestForbiddenIsNotFoundAndErrorsHideBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/config") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		http.Error(w, "secret detail", http.StatusInternalServerError)
	})
	if _, err := c.VMConfig(context.Background(), "node1", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("403 err = %v", err)
	}
	_, err := c.VMStatus(context.Background(), "node1", 1)
	if err == nil || strings.Contains(err.Error(), "secret detail") {
		t.Errorf("500 err = %v", err)
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json/cluster/resources" {
			t.Errorf("redirect followed to %s", r.URL.Path)
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	if _, err := c.FindVM(context.Background(), 1); err == nil {
		t.Error("redirect accepted")
	}
}

func TestInvalidNodeRefusedBeforeRequest(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s", r.URL.Path)
	})
	for _, n := range []string{"", "../cluster", "node1/qemu", "a b"} {
		if _, err := c.VMStatus(context.Background(), n, 100); err == nil {
			t.Errorf("node %q accepted", n)
		}
	}
	if _, err := c.VMConfig(context.Background(), "node1", 0); err == nil {
		t.Error("vmid 0 accepted")
	}
}

func TestUntrustedCertificateRefused(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached a server with an untrusted certificate")
	}))
	defer srv.Close()
	c, err := New(Config{URL: srv.URL, TokenID: "a@pve!b", TokenSecret: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.FindVM(context.Background(), 1); err == nil {
		t.Error("untrusted certificate accepted")
	}
}

func TestDisksAndSizes(t *testing.T) {
	cfg := map[string]any{
		"scsi0":    "local-lvm:vm-105-disk-0,discard=on,size=40G",
		"ide2":     "local-lvm:vm-105-cloudinit,media=cdrom,size=4M",
		"ide0":     "none,media=cdrom",
		"efidisk0": "local-lvm:vm-105-disk-1,efitype=4m,size=528K",
		"virtio1":  "local-lvm:vm-105-disk-2,size=1.5T",
		"net0":     "virtio=AA:BB,bridge=vmbr0",
		"unused0":  "local-lvm:vm-105-disk-9",
	}
	got := Disks(cfg)
	want := []Disk{
		{Slot: "efidisk0", Storage: "local-lvm", Volume: "vm-105-disk-1", SizeBytes: 528 << 10},
		{Slot: "scsi0", Storage: "local-lvm", Volume: "vm-105-disk-0", SizeBytes: 40 << 30},
		{Slot: "unused0", Storage: "local-lvm", Volume: "vm-105-disk-9"},
		{Slot: "virtio1", Storage: "local-lvm", Volume: "vm-105-disk-2", SizeBytes: 3 << 39},
	}
	if len(got) != len(want) {
		t.Fatalf("Disks = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("disk %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if parseSize("bad") != 0 || parseSize("-1G") != 0 || parseSize("1024") != 1024 {
		t.Error("parseSize edge cases")
	}
}

func TestSMBIOSUUID(t *testing.T) {
	cfg := map[string]any{"smbios1": "uuid=8EE9EB8C-FA3E-4977-9DFE-04CCE1953DE3,manufacturer=x"}
	if got := SMBIOSUUID(cfg); got != "8ee9eb8c-fa3e-4977-9dfe-04cce1953de3" {
		t.Errorf("SMBIOSUUID = %q", got)
	}
	if SMBIOSUUID(map[string]any{}) != "" {
		t.Error("missing smbios1 should give empty")
	}
}

// a 403 is still "not visible" to callers but is logged, and a
// 200 without data is a decode error, not a missing VM.
func TestForbiddenLoggedAndEmptyDataIsError(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/config"):
			w.WriteHeader(http.StatusForbidden)
		case strings.HasSuffix(r.URL.Path, "/status/current"):
			w.Write([]byte(`{"data":null}`))
		default:
			w.Write([]byte(`{}`))
		}
	})
	if _, err := c.VMConfig(context.Background(), "node1", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("403 err = %v", err)
	}
	if out := buf.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "403") || strings.Contains(out, "s3cret") {
		t.Errorf("403 log = %q", out)
	}
	if _, err := c.VMStatus(context.Background(), "node1", 1); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("null data err = %v, want a decode error", err)
	}
	if _, err := c.FindVM(context.Background(), 1); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("missing data err = %v, want a decode error", err)
	}
}

func TestCallsAreBounded(t *testing.T) {
	arrived := make(chan struct{}, maxCalls+1)
	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		arrived <- struct{}{}
		<-release
		w.Write([]byte(`{"data":[]}`))
	})
	t.Cleanup(free) // before the server closes, which waits for its handlers
	errs := make(chan error, maxCalls)
	for range maxCalls {
		go func() {
			_, err := c.VMs(context.Background())
			errs <- err
		}()
	}
	for i := range maxCalls {
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of %d calls reached Proxmox", i, maxCalls)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.VMs(ctx); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "free slot") {
		t.Errorf("call beyond the limit: %v", err)
	}
	if len(arrived) != 0 {
		t.Error("a call beyond the limit reached Proxmox")
	}
	free()
	for range maxCalls {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if _, err := c.VMs(context.Background()); err != nil {
		t.Errorf("call after the others finished: %v", err)
	}
}

func TestCreated(t *testing.T) {
	if got := Created(map[string]any{"meta": "creation-qemu=10.0.2,ctime=1700000000"}); got.Unix() != 1700000000 {
		t.Errorf("created %v", got)
	}
	for _, meta := range []any{nil, 5, "", "creation-qemu=10.0.2", "ctime=x", "ctime=-1"} {
		if got := Created(map[string]any{"meta": meta}); !got.IsZero() {
			t.Errorf("%v: created %v, want none", meta, got)
		}
	}
}

func TestLiveKeepsTheStateInsideQEMU(t *testing.T) {
	for _, tc := range []struct{ row, status, qmp string }{
		{"running", "running", "running"},
		{"stopped", "stopped", "stopped"},
		{"paused", "running", "paused"},
		{"io-error", "running", "io-error"},
	} {
		r := Resource{Status: tc.row, Lock: "backup", MaxCPU: 4, CPU: 0.5, MaxMem: 8, Mem: 3, Uptime: 60}
		got := *r.Live()
		want := Status{Status: tc.status, QMPStatus: tc.qmp, Lock: "backup", CPUs: 4, CPU: 0.5, MaxMem: 8, Mem: 3, Uptime: 60}
		if got != want {
			t.Errorf("%s: %+v, want %+v", tc.row, got, want)
		}
	}
	for _, status := range []string{"", "unknown"} {
		if got := (&Resource{Status: status}).Live(); got != nil {
			t.Errorf("%q: %+v, want nil", status, got)
		}
	}
}
