package handler

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

// fakeProxmoxAPI serves the four Proxmox VE API reads the backend makes,
// over TLS, and records every request. VM 105 carries the UUID of worker-a;
// VM 106 carries a different UUID than worker-b expects, as after a VM ID
// was reused.
func fakeProxmoxAPI(t *testing.T) (*proxmox.Client, func() []string) {
	t.Helper()
	var (
		mu   sync.Mutex
		seen []string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Header.Get("Authorization") != "PVEAPIToken=reader@pve!argoplane=test-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api2/json/cluster/resources":
			w.Write([]byte(`{"data":[
				{"id":"qemu/105","vmid":105,"type":"qemu","node":"node2","name":"worker-a","status":"running","pool":"k8s","tags":"k8s","maxcpu":4,"cpu":0.25,"maxmem":8589934592,"mem":1073741824,"uptime":7100},
				{"id":"qemu/106","vmid":106,"type":"qemu","node":"node1","name":"someone-else","status":"running","pool":"other"}]}`))
		case "/api2/json/nodes/node2/qemu/105/config":
			w.Write([]byte(`{"data":{"cores":4,"sockets":1,"smbios1":"uuid=` + strings.ToUpper(uuid105) + `","scsi0":"local-lvm:vm-105-disk-0,size=40G","ide2":"none,media=cdrom"}}`))
		case "/api2/json/nodes/node1/qemu/106/config":
			w.Write([]byte(`{"data":{"cores":2,"smbios1":"uuid=99999999-9999-9999-9999-999999999999","scsi0":"other:vm-106-disk-0,size=10G"}}`))
		case "/api2/json/nodes/node2/qemu/105/rrddata":
			switch r.URL.RawQuery {
			case "cf=AVERAGE&timeframe=day":
			case "cf=MAX&timeframe=day":
				w.Write([]byte(`{"data":[{"time":1700000000,"cpu":0.75},{"time":1700000060}]}`))
				return
			default:
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Write([]byte(`{"data":[{"time":1700000000,"cpu":0.25,"maxcpu":4,"mem":2147483648,"maxmem":8589934592,"netin":1000.5,"netout":20,"diskread":0,"diskwrite":4096,"memhost":3221225472,"pressurecpusome":1.5,"pressurememorysome":0,"pressureiosome":2.25},{"time":1700000060}]}`))
		case "/api2/json/nodes/node2/qemu/105/status/current":
			w.Write([]byte(`{"data":{"status":"running","qmpstatus":"running","cpus":4,"cpu":0.125,"maxmem":8589934592,"mem":2147483648,"uptime":7200}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	roots := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	c, err := proxmox.New(proxmox.Config{URL: srv.URL, TokenID: "reader@pve!argoplane", TokenSecret: "test-secret", RootCAs: roots})
	if err != nil {
		t.Fatal(err)
	}
	return c, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

// TestAgainstFakeProxmoxAPI runs the handler with the real Proxmox client
// against a fake Proxmox API: the matching VM is shown, the VM whose UUID
// differs is not, and only GET requests reach Proxmox.
func TestAgainstFakeProxmoxAPI(t *testing.T) {
	pve, seen := fakeProxmoxAPI(t)
	h := newHandler(t, pve)

	w, body := do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-a", "argocd:team-a")
	if w.Code != http.StatusOK || body["error"] != nil {
		t.Fatalf("worker-a: status %d body %v", w.Code, body)
	}
	if body["node"] != "node2" || body["state"] != "running" || body["vmName"] != "worker-a" ||
		body["memoryBytes"] != float64(8<<30) || body["cores"] != float64(4) {
		t.Errorf("worker-a view %v", body)
	}
	if disks, _ := body["disks"].([]any); len(disks) != 1 {
		t.Errorf("worker-a disks %v, want only scsi0", body["disks"])
	}

	w, body = do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-b", "argocd:team-a")
	if w.Code != http.StatusOK || body["error"] == nil {
		t.Fatalf("worker-b: status %d body %v", w.Code, body)
	}
	for _, k := range []string{"node", "vmName", "pool", "state", "disks", "memoryBytes"} {
		if body[k] != nil {
			t.Errorf("worker-b: %s = %v shown for another VM", k, body[k])
		}
	}

	w, body = do(t, h.Cluster, "/api/v1/cluster?namespace=team-a&name=ci", "argocd:team-a")
	if w.Code != http.StatusOK {
		t.Fatalf("cluster: status %d body %v", w.Code, body)
	}
	ms, _ := body["machines"].([]any)
	if len(ms) != 3 {
		t.Fatalf("cluster machines %v", body["machines"])
	}
	// These values differ from those of status/current, so the row is their source.
	if row := ms[0].(map[string]any); row["cpuUsage"] != 0.25 || row["memoryUsedBytes"] != float64(1<<30) || row["uptimeSeconds"] != float64(7100) || row["cpus"] != float64(4) {
		t.Errorf("worker-a in the cluster view %v", row)
	}

	w, _ = do(t, h.Machine, "/api/v1/machine?namespace=team-b&name=worker-s", "argocd:team-a")
	if w.Code != http.StatusForbidden {
		t.Errorf("other team's machine: status %d", w.Code)
	}

	for _, s := range seen() {
		if !strings.HasPrefix(s, "GET ") {
			t.Errorf("non-GET request reached Proxmox: %s", s)
		}
		if strings.Contains(s, "/106/status") {
			t.Errorf("status of a VM whose UUID did not match was read: %s", s)
		}
	}
}
