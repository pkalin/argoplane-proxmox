// Package prometheus is a small client for the query API of Prometheus and
// compatible servers such as Mimir.
package prometheus

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pkalin/argoplane-proxmox/backend/internal/limit"
)

// maxBody bounds a response body. The largest answers are range queries, at most
// 240 points for each of 50 machines.
const maxBody = 8 << 20

// Client queries one Prometheus.
type Client struct {
	base      *url.URL
	orgID     string
	tokenFile string
	http      *http.Client
	limit     *limit.Limiter
}

// Config holds what New needs.
type Config struct {
	// URL is the base of the query API, with its path prefix if it has one.
	URL string
	// OrgID is sent as X-Scope-OrgID when set.
	OrgID string
	// TokenFile holds a bearer token. It is read for every query, so a rotated
	// token needs no restart.
	TokenFile string
	// RootCAs verifies the certificate. Nil means the system roots.
	RootCAs *x509.CertPool
	Timeout time.Duration
}

// New returns a client for an http:// or https:// query API. A token is only
// accepted with https.
func New(cfg Config) (*Client, error) {
	u, err := url.Parse(strings.TrimSuffix(cfg.URL, "/"))
	if err != nil {
		return nil, errors.New("prometheus url cannot be parsed") // the error would repeat a password
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("prometheus url must be http(s)://host[:port][/path], without user, query or fragment")
	}
	c := &Client{base: u, orgID: cfg.OrgID, tokenFile: cfg.TokenFile, limit: limit.New()}
	if cfg.TokenFile != "" {
		if u.Scheme != "https" {
			return nil, errors.New("a prometheus token needs an https url")
		}
		if _, err := c.token(); err != nil {
			return nil, err
		}
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = limit.MaxCalls
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: cfg.RootCAs}
	c.http = &http.Client{
		Timeout:   timeout,
		Transport: transport,
		// Never follow a redirect: it would carry the token to another URL.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c, nil
}

// URL is the base URL, or empty for a nil client.
func (c *Client) URL() string {
	if c == nil {
		return ""
	}
	return c.base.String()
}

func (c *Client) token() (string, error) {
	b, err := os.ReadFile(c.tokenFile)
	if err != nil {
		return "", fmt.Errorf("read prometheus token: %w", err)
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", errors.New("prometheus token file is empty")
	}
	return t, nil
}

// Point is one value of a series.
type Point struct {
	Time  int64
	Value float64
}

// Series is one series of an answer. An instant query gives one point each.
type Series struct {
	Labels map[string]string
	Points []Point
}

// Query evaluates an expression now.
func (c *Client) Query(ctx context.Context, expr string) ([]Series, error) {
	return c.query(ctx, "query", url.Values{"query": {expr}})
}

// QueryRange evaluates an expression at every step from start to end.
func (c *Client) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]Series, error) {
	return c.query(ctx, "query_range", url.Values{
		"query": {expr},
		"start": {strconv.FormatInt(start.Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {strconv.FormatInt(int64(step/time.Second), 10)},
	})
}

// sample is a [time, "value"] pair of the API.
type sample [2]any

// point reads a sample. A value that is not a finite number is left out: it is
// no measurement, and JSON cannot carry it on.
func (s sample) point() (Point, bool, error) {
	t, isTime := s[0].(float64)
	text, isText := s[1].(string)
	if !isTime || !isText {
		return Point{}, false, errors.New("unexpected sample")
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return Point{}, false, errors.New("unexpected sample value")
	}
	return Point{Time: int64(t), Value: v}, !math.IsNaN(v) && !math.IsInf(v, 0), nil
}

// query posts a form to /api/v1/<endpoint>. POST keeps long queries out of the
// URL, which proxies limit.
func (c *Client) query(ctx context.Context, endpoint string, form url.Values) ([]Series, error) {
	release, err := c.limit.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("prometheus %s: wait for a free slot: %w", endpoint, err)
	}
	defer release()
	u := *c.base
	u.Path += "/api/v1/" + endpoint
	u.RawPath = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if c.orgID != "" {
		req.Header.Set("X-Scope-OrgID", c.orgID)
	}
	if c.tokenFile != "" {
		token, err := c.token()
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("prometheus %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("prometheus %s: read body: %w", endpoint, err)
	}
	var answer struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   *struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  *sample           `json:"value"`
				Values []sample          `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	decodeErr := json.Unmarshal(body, &answer)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus %s: status %d: %.200s", endpoint, resp.StatusCode, answer.Error)
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("prometheus %s: decode: %w", endpoint, decodeErr)
	}
	if answer.Status != "success" || answer.Data == nil {
		return nil, fmt.Errorf("prometheus %s: no result: %.200s", endpoint, answer.Error)
	}
	out := make([]Series, 0, len(answer.Data.Result))
	for _, r := range answer.Data.Result {
		if r.Value != nil {
			r.Values = []sample{*r.Value}
		}
		s := Series{Labels: r.Metric, Points: make([]Point, 0, len(r.Values))}
		for _, raw := range r.Values {
			p, ok, err := raw.point()
			if err != nil {
				return nil, fmt.Errorf("prometheus %s: decode: %w", endpoint, err)
			}
			if ok {
				s.Points = append(s.Points, p)
			}
		}
		if len(s.Points) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}
