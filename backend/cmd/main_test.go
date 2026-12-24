package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testCAPEM(t *testing.T) string {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestRootCAs(t *testing.T) {
	t.Parallel()

	good := testCAPEM(t)
	goodFile := filepath.Join(t.TempDir(), "ca.crt")

	if err := os.WriteFile(goodFile, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}

	badFile := filepath.Join(t.TempDir(), "bad.crt")
	if err := os.WriteFile(badFile, []byte("not pem"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		file    string
		inline  string
		wantNil bool
		wantErr bool
	}{
		{name: "none means system roots", wantNil: true},
		{name: "file", file: goodFile},
		{name: "inline", inline: good},
		{name: "file and inline", file: goodFile, inline: good},
		{name: "missing file", file: filepath.Join(t.TempDir(), "absent"), wantErr: true},
		{name: "file without certificate", file: badFile, wantErr: true},
		{name: "inline without certificate", inline: "not pem", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool, err := rootCAs(tt.file, tt.inline)

			switch {
			case tt.wantErr && err == nil:
				t.Fatal("expected an error")
			case !tt.wantErr && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case !tt.wantErr && tt.wantNil != (pool == nil):
				t.Fatalf("pool nil = %v, want %v", pool == nil, tt.wantNil)
			}
		})
	}
}

func TestSplitList(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]int{"": 0, " , ,": 0, "argocd": 1, "argocd, team-a,": 2} {
		if got := splitList(in); len(got) != want {
			t.Errorf("splitList(%q) = %q, want %d entries", in, got, want)
		}
	}
}

func TestSources(t *testing.T) {
	t.Parallel()

	pve := Config{ProxmoxURL: "https://pve:8006", ProxmoxTokenID: "a@pve!b", ProxmoxTokenSecret: "s"}
	both := pve
	both.PrometheusURL = "http://mimir/prometheus"
	lostURL := both
	lostURL.ProxmoxURL = ""

	tests := []struct {
		name              string
		cfg               Config
		wantPVE, wantProm bool
		wantErr           bool
	}{
		{name: "none", wantErr: true},
		{name: "proxmox", cfg: pve, wantPVE: true},
		{name: "prometheus", cfg: Config{PrometheusURL: "http://mimir"}, wantProm: true},
		{name: "both", cfg: both, wantPVE: true, wantProm: true},
		{name: "proxmox without token", cfg: Config{ProxmoxURL: "https://pve:8006"}, wantErr: true},
		{name: "token without proxmox url", cfg: lostURL, wantErr: true},
		{name: "bad prometheus url", cfg: Config{PrometheusURL: "mimir"}, wantErr: true},
		{name: "missing prometheus ca", cfg: Config{PrometheusURL: "https://mimir", PrometheusCAFile: "/absent"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p, m, err := sources(tt.cfg)
			if (err != nil) != tt.wantErr || (p != nil) != tt.wantPVE || (m != nil) != tt.wantProm {
				t.Fatalf("proxmox %v, prometheus %v, error %v", p != nil, m != nil, err)
			}
		})
	}
}

func TestGuestConfig(t *testing.T) {
	t.Parallel()

	ok := Config{PrometheusClusterLabel: "cluster", PrometheusNodeExporterLabel: "instance", PrometheusKubeStateLabel: "node",
		PrometheusClusterValues: "team-a/ci=prod, team-b/ci=test"}
	got, err := guestConfig(ok)
	if err != nil || len(got.ClusterValues) != 2 || got.ClusterValues["team-a/ci"] != "prod" {
		t.Fatalf("%v %v", got, err)
	}
	for name, change := range map[string]func(*Config){
		"label":     func(c *Config) { c.PrometheusClusterLabel = `a="b"` },
		"name":      func(c *Config) { c.PrometheusNodeExporterLabel = "__name__" },
		"no value":  func(c *Config) { c.PrometheusClusterValues = "team-a/ci=" },
		"namespace": func(c *Config) { c.PrometheusClusterValues = "ci=prod" },
		"twice":     func(c *Config) { c.PrometheusClusterValues = "a/b=c,a/b=d" },
		"one value": func(c *Config) { c.PrometheusClusterValues = "a/b=c,d/e=c" },
	} {
		cfg := ok
		change(&cfg)
		if _, err := guestConfig(cfg); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
