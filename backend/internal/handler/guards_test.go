package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// a machine whose providerID carries no UUID must not be shown the
// VM behind its ID, because nothing proves that VM is this machine's.
func TestMachineWithoutProviderUUIDSkipsProxmox(t *testing.T) {
	for _, name := range []string{"pid-unset", "pid-empty", "pid-bare", "pid-blank", "pid-noscheme"} {
		pve := &fakePVE{uuid: map[int]string{105: uuid105}}
		h := newHandler(t, pve)
		_, body := do(t, h.Machine, "/api/v1/machine?namespace=team-a&name="+name, "argocd:team-a")
		if body["error"] != "the machine has no providerID yet" || len(pve.calls) != 0 {
			t.Errorf("%s: error %v calls %v", name, body["error"], pve.calls)
		}
		for _, k := range []string{"node", "vmName", "pool", "state", "tags", "disks"} {
			if body[k] != nil {
				t.Errorf("%s: %s = %v leaked", name, k, body[k])
			}
		}
	}
}

// when the config read fails, nothing from FindVM is shown,
// because the UUID was never checked.
func TestViewHidesFindVMFieldsWhenConfigFails(t *testing.T) {
	for _, cerr := range []error{errors.New("boom"), context.DeadlineExceeded} {
		pve := &fakePVE{uuid: map[int]string{105: uuid105}, configErr: cerr}
		h := newHandler(t, pve)
		w, body := do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-a", "argocd:team-a")
		if w.Code != http.StatusOK || body["error"] == nil {
			t.Fatalf("status %d body %v", w.Code, body)
		}
		for _, k := range []string{"node", "vmName", "pool", "state", "tags"} {
			if body[k] != nil {
				t.Errorf("%s = %v leaked before the UUID check", k, body[k])
			}
		}
	}
}

// every Proxmox call runs under a deadline below WriteTimeout.
func TestHandlersSetDeadline(t *testing.T) {
	pve := &fakePVE{uuid: map[int]string{105: uuid105}}
	h := newHandler(t, pve)
	do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-a", "argocd:team-a")
	do(t, h.Cluster, "/api/v1/cluster?namespace=team-a&name=ci", "argocd:team-a")
	if len(pve.deadlines) == 0 {
		t.Fatal("no Proxmox call recorded")
	}
	for i, d := range pve.deadlines {
		if d <= 0 || d >= 60*time.Second {
			t.Errorf("call %d (%s) ran with deadline %v, want below the 60s WriteTimeout", i, pve.calls[i], d)
		}
	}
}

// the Cluster view reads the VM list once and the configuration of each VM.
func TestClusterListsVMsOnce(t *testing.T) {
	pve := &fakePVE{uuid: map[int]string{105: uuid105, 106: "11111111-2222-3333-4444-555555555555"}}
	h := newHandler(t, pve)
	w, body := do(t, h.Cluster, "/api/v1/cluster?namespace=team-a&name=ci", "argocd:team-a")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	calls := slices.Sorted(slices.Values(pve.calls))
	if want := []string{"config node2", "config node2", "list"}; !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
	ms := body["machines"].([]any)
	if ms[0].(map[string]any)["node"] != "node2" || ms[1].(map[string]any)["node"] != "node2" {
		t.Errorf("machines = %v", ms)
	}
}

// the Cluster view reads several machines at once, but never more than
// clusterWorkers, and keeps them in name order.
func TestClusterReadsMachinesInParallel(t *testing.T) {
	var running, peak atomic.Int32
	pve := &fakePVE{uuid: map[int]string{105: uuid105}, onConfig: func() {
		n := running.Add(1)
		defer running.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(20 * time.Millisecond)
	}}
	h := newHandler(t, pve)
	w, body := do(t, h.Cluster, "/api/v1/cluster?namespace=team-a&name=big", "argocd:team-a")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	if p := peak.Load(); p < 2 || p > clusterWorkers {
		t.Errorf("%d machines read at once, want 2 to %d", p, clusterWorkers)
	}
	ms := body["machines"].([]any)
	if len(ms) != bigCluster {
		t.Fatalf("%d machines, want %d", len(ms), bigCluster)
	}
	for i, m := range ms {
		if got, want := m.(map[string]any)["name"], fmt.Sprintf("big-%02d", i); got != want {
			t.Errorf("machine %d is %v, want %s", i, got, want)
		}
	}
}

// the Cluster view starts no new machine once the request ends.
func TestClusterStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pve := &fakePVE{uuid: map[int]string{105: uuid105}, onConfig: cancel}
	h := newHandler(t, pve)
	r := httptest.NewRequest(http.MethodGet, "/api/v1/cluster?namespace=team-a&name=big", nil).WithContext(ctx)
	r.Header.Set("Argocd-Application-Name", "argocd:team-a")
	w := httptest.NewRecorder()
	h.Cluster(w, r)
	configs := 0
	for _, c := range pve.calls {
		if strings.HasPrefix(c, "config") {
			configs++
		}
	}
	// Only the machines already being read when the context ended.
	if configs < 1 || configs > clusterWorkers {
		t.Errorf("%d machines read, want 1 to %d", configs, clusterWorkers)
	}
	if n := strings.Count(w.Body.String(), "request deadline"); n != bigCluster-configs {
		t.Errorf("%d machines marked as not read, want %d", n, bigCluster-configs)
	}
}

func TestLargeClusterKeepsItsControlPlane(t *testing.T) {
	pve := &fakePVE{uuid: map[int]string{105: uuid105}}
	h := newHandler(t, pve)
	for i := range maxMachines + 1 {
		m := machine("team-a", fmt.Sprintf("m-%02d", i), "huge", 105, uuid105)
		if i == maxMachines {
			m.SetLabels(map[string]string{clusterNameLabel: "huge", controlPlaneLabel: ""})
		}
		if _, err := h.kube.Resource(proxmoxMachineGVR).Namespace("team-a").Create(t.Context(), m, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// The deadline has passed for all of them, and the role is still known.
	ctx, cancel := context.WithCancel(t.Context())
	pve.onConfig = cancel
	r := httptest.NewRequest(http.MethodGet, "/api/v1/cluster?namespace=team-a&name=huge", nil).WithContext(ctx)
	r.Header.Set("Argocd-Application-Name", "argocd:team-a")
	w := httptest.NewRecorder()
	h.Cluster(w, r)
	var view ClusterView
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Truncated || len(view.Machines) != maxMachines || view.Machines[0].Name != "m-50" || !view.Machines[0].ControlPlane {
		t.Errorf("truncated %v, %d machines, first %+v", view.Truncated, len(view.Machines), view.Machines[0])
	}
}

func TestOutOfTimeKeepsTheRole(t *testing.T) {
	m := machine("team-a", "cp", "x", 105, uuid105)
	m.SetLabels(map[string]string{controlPlaneLabel: "", controlPlaneNameLabel: "x-cp"})
	if v := kubeView(m); !v.ControlPlane || v.Group != "x-cp" || v.Name != "cp" {
		t.Errorf("view %+v", v)
	}
}

func TestClusterNameMustFitALabel(t *testing.T) {
	h := newHandler(t, &fakePVE{})
	if w, _ := do(t, h.Cluster, "/api/v1/cluster?namespace=team-a&name="+strings.Repeat("a", 64), "argocd:team-a"); w.Code != http.StatusBadRequest {
		t.Errorf("status %d, want 400", w.Code)
	}
}

// a node that stopped reporting must not show its VMs as idle.
func TestClusterSaysWhenProxmoxHasNoState(t *testing.T) {
	h := newHandler(t, &fakePVE{uuid: map[int]string{105: uuid105}, state: "unknown"})
	_, body := do(t, h.Cluster, "/api/v1/cluster?namespace=team-a&name=ci", "argocd:team-a")
	row := body["machines"].([]any)[0].(map[string]any)
	if row["error"] != "Proxmox has no current state of this VM" || row["node"] != "node2" {
		t.Errorf("machine %v", row)
	}
}
