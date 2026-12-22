package handler

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

func TestClusterHistoryAgainstFakeProxmoxAPI(t *testing.T) {
	pve, seen := fakeProxmoxAPI(t)
	w, body := do(t, newHandler(t, pve).ClusterHistory, "/api/v1/cluster/history?namespace=team-a&name=ci&range=day", "argocd:team-a")
	machines, _ := body["machines"].([]any)
	times, _ := body["times"].([]any)
	if w.Code != http.StatusOK || body["range"] != "day" || len(machines) != 3 || len(times) != 1 {
		t.Fatalf("status %d body %v", w.Code, body)
	}
	a, b := machines[0].(map[string]any), machines[1].(map[string]any)
	if a["name"] != "worker-a" || a["error"] != nil || a["cpu"].([]any)[0] != 0.25 || a["mem"].([]any)[0] != 0.25 {
		t.Errorf("worker-a %v", a)
	}
	// VM 106 carries another UUID.
	if b["name"] != "worker-b" || b["error"] == nil || b["cpu"].([]any)[0] != nil {
		t.Errorf("worker-b %v", b)
	}
	lists := 0
	for _, s := range seen() {
		if strings.Contains(s, "/106/rrddata") {
			t.Errorf("history of a VM whose UUID did not match was read: %s", s)
		}
		if strings.HasSuffix(s, "/cluster/resources") {
			lists++
		}
	}
	if lists != 1 {
		t.Errorf("%d VM lists read, want 1", lists)
	}
}

func TestClusterHistoryRefusalsAndFailures(t *testing.T) {
	for query, want := range map[string]int{
		"namespace=team-b&name=cluster-b&range=day": http.StatusForbidden,
		"namespace=team-a&name=ci":                  http.StatusBadRequest,
		"namespace=team-a&name=ci&range=year":       http.StatusBadRequest,
	} {
		pve := &fakePVE{uuid: map[int]string{105: uuid105}}
		w, _ := do(t, newHandler(t, pve).ClusterHistory, "/api/v1/cluster/history?"+query, "argocd:team-a")
		if w.Code != want || len(pve.calls) != 0 {
			t.Errorf("%s: status %d, want %d; Proxmox calls %v", query, w.Code, want, pve.calls)
		}
	}

	pve := &fakePVE{uuid: map[int]string{105: uuid105}, historyErr: proxmox.ErrNotFound}
	w, body := do(t, newHandler(t, pve).ClusterHistory, "/api/v1/cluster/history?namespace=team-a&name=big&range=hour", "argocd:team-a")
	machines, _ := body["machines"].([]any)
	if w.Code != http.StatusOK || len(machines) != bigCluster || machines[0].(map[string]any)["error"] == nil {
		t.Errorf("status %d body %v", w.Code, body)
	}

	w, body = do(t, newHandler(t, pve).ClusterHistory, "/api/v1/cluster/history?namespace=team-a&name=none&range=hour", "argocd:team-a")
	machines, ok := body["machines"].([]any)
	if w.Code != http.StatusOK || !ok || len(machines) != 0 {
		t.Errorf("a cluster without machines: status %d body %v", w.Code, body)
	}
}

func TestAlign(t *testing.T) {
	rows := [][]proxmox.Sample{
		{{Time: 120, CPU: num(1), Mem: num(1), MaxMem: num(4)}, {Time: 150, CPU: num(3)}, {Time: 180}},
		{{Time: 185, CPU: num(5), Mem: num(1), MaxMem: num(0)}},
		nil,
	}
	machines := make([]MachineHistory, 3)
	if times := align(rows, 60, machines); !slices.Equal(times, []int64{120, 180}) {
		t.Fatalf("times %v", times)
	}
	if *machines[0].CPU[0] != 2 || machines[0].CPU[1] != nil || *machines[0].Mem[0] != 0.25 {
		t.Errorf("machine 0: %v %v", machines[0].CPU, machines[0].Mem)
	}
	if machines[1].CPU[0] != nil || *machines[1].CPU[1] != 5 || machines[1].Mem[1] != nil {
		t.Errorf("machine 1: %v %v", machines[1].CPU, machines[1].Mem)
	}
	if len(machines[2].CPU) != 2 || machines[2].CPU[0] != nil {
		t.Errorf("machine 2: %v", machines[2].CPU)
	}
	// Three samples in one step and one in the next: (1+1+1+5)/4, not (1+5)/2.
	unevenRows := [][]proxmox.Sample{{{Time: 60, CPU: num(1)}, {Time: 80, CPU: num(1)}, {Time: 100, CPU: num(1)}, {Time: 120, CPU: num(5)}}}
	uneven := make([]MachineHistory, len(unevenRows))
	align(unevenRows, 60, uneven)
	if uneven[0].CPUAvg == nil || *uneven[0].CPUAvg != 2 || uneven[0].MemAvg != nil {
		t.Errorf("averages %v %v", uneven[0].CPUAvg, uneven[0].MemAvg)
	}
	if times := align(nil, 60, nil); times == nil || len(times) != 0 {
		t.Errorf("no machines: %v", times)
	}
}
