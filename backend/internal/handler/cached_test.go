package handler

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/pkalin/argoplane-proxmox/backend/internal/cache"
)

func cachedHandler(t *testing.T, pve *fakePVE) *Handler {
	t.Helper()
	h := newHandler(t, pve)
	h.UseCache(cache.New(time.Minute, time.Second, 100_000))
	return h
}

const historyA = "/api/v1/machine/history?namespace=team-a&name=worker-a&range=day"

// the cluster view and its charts are read once; a single machine is read every
// time, and every request is authorized.
func TestCachedReads(t *testing.T) {
	pve := &fakePVE{uuid: map[int]string{105: uuid105}}
	h := cachedHandler(t, pve)

	for range 2 {
		do(t, h.Cluster, clusterCI, "argocd:team-a")
		do(t, h.History, historyA, "argocd:team-a")
	}
	history := []string{"history node2 day AVERAGE", "config node2", "history node2 day MAX", "config node2"}
	// The list has no VM for worker-b, so only worker-a has a configuration.
	if want := append([]string{"list", "config node2"}, history...); !slices.Equal(pve.calls, want) {
		t.Errorf("calls = %v, want %v", pve.calls, want)
	}
	pve.calls = nil
	for range 2 {
		do(t, h.Machine, workerA, "argocd:team-a")
	}
	want := []string{"list", "config node2", "status node2", "list", "config node2", "status node2"}
	if !slices.Equal(pve.calls, want) {
		t.Errorf("calls = %v, want %v", pve.calls, want)
	}
	if w, _ := do(t, h.Cluster, clusterCI, "argocd:other"); w.Code != http.StatusForbidden {
		t.Errorf("another application: status %d", w.Code)
	}
}

// the VM ID of a machine goes to another VM while reads of it are kept.
func TestCacheDoesNotMixTwoVMs(t *testing.T) {
	const other = "99999999-9999-9999-9999-999999999999"

	pve := &fakePVE{uuid: map[int]string{105: uuid105}}
	h := cachedHandler(t, pve)
	do(t, h.Cluster, clusterCI, "argocd:team-a")
	pve.uuid[105] = other
	for name, got := range map[string]func() map[string]any{
		"machine": func() map[string]any { _, b := do(t, h.Machine, workerA, "argocd:team-a"); return b },
		// The configuration that identified the VM is still kept.
		"history": func() map[string]any { _, b := do(t, h.History, historyA, "argocd:team-a"); return b },
	} {
		body := got()
		if body["error"] != otherVM || body["state"] != nil || body["node"] != nil {
			t.Errorf("%s: %v", name, body)
		}
		if points, _ := body["points"].([]any); len(points) != 0 {
			t.Errorf("%s: points %v", name, points)
		}
	}

	// The list is kept, the configuration of the VM that took the ID is read now.
	pve = &fakePVE{uuid: map[int]string{105: uuid105}, configName: "successor"}
	h = cachedHandler(t, pve)
	_, body := do(t, h.Cluster, clusterCI, "argocd:team-a")
	row := body["machines"].([]any)[0].(map[string]any)
	if row["error"] != "the VM changed while it was read" || row["state"] != nil || row["vmName"] != nil {
		t.Errorf("row %v", row)
	}
}

// the answer that identified a VM is kept, and its ID has another name when the
// state is read.
func TestCachedIdentityDoesNotTakeTheStateOfAnotherVM(t *testing.T) {
	f := &fakeProm{}
	f.vm("105", "worker-a", "pve-01")
	f.node("pve-01", 1)
	k := newHandler(t, nil)
	h := NewFromPrometheus(k.kube, Cached(f.serve(t), cache.New(time.Minute, time.Second, 100_000)), "", k.auth)
	do(t, h.History, historyA, "argocd:team-a")

	f.mu.Lock()
	f.series = nil
	f.vm("105", "successor", "pve-01")
	f.node("pve-01", 1)
	f.mu.Unlock()
	_, body := do(t, h.Machine, workerA, "argocd:team-a")
	if body["error"] != "Prometheus has no current state of this VM" || body["state"] != nil || body["memoryBytes"] != nil {
		t.Errorf("body %v", body)
	}
}

func TestCachedQueries(t *testing.T) {
	f := &fakeProm{}
	f.vm("105", "worker-a", "pve-01")
	f.node("pve-01", 1)
	k := newHandler(t, nil)
	h := NewFromPrometheus(k.kube, Cached(f.serve(t), cache.New(time.Minute, time.Second, 100_000)), "", k.auth)
	for range 2 {
		if _, body := do(t, h.Machine, workerA, "argocd:team-a"); body["error"] != nil {
			t.Fatalf("body %v", body)
		}
	}
	if len(f.queries) != 2 {
		t.Errorf("queries %q", f.queries)
	}
}
