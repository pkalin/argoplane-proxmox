package handler

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

func num(v float64) *float64 { return &v }

func TestHistoryAgainstFakeProxmoxAPI(t *testing.T) {
	pve, seen := fakeProxmoxAPI(t)
	h := newHandler(t, pve)
	w, body := do(t, h.History, "/api/v1/machine/history?namespace=team-a&name=worker-a&range=day", "argocd:team-a")
	if w.Code != http.StatusOK || body["error"] != nil || body["range"] != "day" {
		t.Fatalf("status %d body %v", w.Code, body)
	}
	points, _ := body["points"].([]any)
	if len(points) != 2 {
		t.Fatalf("points %v", body["points"])
	}
	first, second := points[0].(map[string]any), points[1].(map[string]any)
	if first["cpu"] != 0.25 || first["netIn"] != 1000.5 || first["maxMem"] != float64(8<<30) {
		t.Errorf("first point %v", first)
	}
	if first["cpuPeak"] != 0.75 || first["memHost"] != float64(3<<30) || first["waitCPU"] != 1.5 ||
		first["waitMem"] != float64(0) || first["waitDisk"] != 2.25 {
		t.Errorf("first point %v", first)
	}
	stats, _ := body["stats"].(map[string]any)
	if cpu, _ := stats["cpu"].(map[string]any); cpu["avg"] != 0.25 || cpu["max"] != 0.75 {
		t.Errorf("stats %v", stats)
	}
	if v, ok := second["cpu"]; !ok || v != nil {
		t.Errorf("a row without values must be a gap, got %v", second)
	}
	if !slices.Contains(seen(), "GET /api2/json/nodes/node2/qemu/105/rrddata") {
		t.Errorf("requests %v", seen())
	}

	// VM 106 carries another UUID, so its history must not be read.
	w, body = do(t, h.History, "/api/v1/machine/history?namespace=team-a&name=worker-b&range=day", "argocd:team-a")
	points, _ = body["points"].([]any)
	if w.Code != http.StatusOK || body["error"] == nil || len(points) != 0 {
		t.Errorf("worker-b: status %d body %v", w.Code, body)
	}
	for _, s := range seen() {
		if strings.Contains(s, "/106/rrddata") {
			t.Errorf("history of a VM whose UUID did not match was read: %s", s)
		}
	}
}

func TestHistoryRefusals(t *testing.T) {
	cases := []struct {
		name, query string
		want        int
	}{
		{"other team", "namespace=team-b&name=worker-s&range=day", http.StatusForbidden},
		{"no range", "namespace=team-a&name=worker-a", http.StatusBadRequest},
		{"unknown range", "namespace=team-a&name=worker-a&range=year", http.StatusBadRequest},
		{"missing machine", "namespace=team-a&name=ghost&range=day", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pve := &fakePVE{uuid: map[int]string{105: uuid105, 107: uuid105}}
			w, _ := do(t, newHandler(t, pve).History, "/api/v1/machine/history?"+tc.query, "argocd:team-a")
			if w.Code != tc.want || len(pve.calls) != 0 {
				t.Errorf("status %d, want %d; Proxmox calls %v", w.Code, tc.want, pve.calls)
			}
		})
	}
}

func TestHistoryReportsAFailedRead(t *testing.T) {
	pve := &fakePVE{uuid: map[int]string{105: uuid105}, historyErr: proxmox.ErrNotFound}
	w, body := do(t, newHandler(t, pve).History, "/api/v1/machine/history?namespace=team-a&name=worker-a&range=hour", "argocd:team-a")
	points, ok := body["points"].([]any)
	if w.Code != http.StatusOK || body["error"] == nil || !ok || len(points) != 0 {
		t.Errorf("status %d body %v", w.Code, body)
	}
}

func TestHistoryPeaks(t *testing.T) {
	cases := []struct {
		timeframe, calls string
		peaksErr         error
	}{
		{"hour", "history node2 hour AVERAGE,config node2", nil},
		{"week", "history node2 week AVERAGE,config node2,history node2 week MAX,config node2", nil},
		{"week", "history node2 week AVERAGE,config node2,history node2 week MAX", errors.New("no peaks")},
	}
	for _, tc := range cases {
		pve := &fakePVE{uuid: map[int]string{105: uuid105}, peaksErr: tc.peaksErr}
		_, body := do(t, newHandler(t, pve).History, "/api/v1/machine/history?namespace=team-a&name=worker-a&range="+tc.timeframe, "argocd:team-a")
		points, _ := body["points"].([]any)
		if body["error"] != nil || len(points) != 1 {
			t.Errorf("%s: body %v", tc.timeframe, body)
		}
		if got := strings.Join(pve.calls, ","); !strings.HasSuffix(got, tc.calls) || strings.Count(got, "history") != strings.Count(tc.calls, "history") {
			t.Errorf("%s: calls %v", tc.timeframe, got)
		}
	}
}

func TestSinceDropsAnEarlierVM(t *testing.T) {
	rows := []proxmox.Sample{{Time: 100}, {Time: 160}, {Time: 220}, {Time: 280}}
	cases := []struct {
		created time.Time
		want    int
	}{
		{time.Time{}, 4},
		{time.Unix(10, 0), 4},
		{time.Unix(150, 0), 2}, // the row at 160 may average seconds before 150
		{time.Unix(160, 0), 2},
		{time.Unix(500, 0), 0},
	}
	for _, tc := range cases {
		if got := since(rows, tc.created); len(got) != tc.want {
			t.Errorf("created %d: %d rows, want %d", tc.created.Unix(), len(got), tc.want)
		}
	}
	if got := since(nil, time.Unix(1, 0)); len(got) != 0 {
		t.Errorf("no rows: %v", got)
	}
}

func TestSinceSortsRows(t *testing.T) {
	rows := []proxmox.Sample{{Time: 220}, {Time: 100}, {Time: 280}, {Time: 160}}
	if got := since(rows, time.Unix(150, 0)); len(got) != 2 || got[0].Time != 220 || got[1].Time != 280 {
		t.Errorf("rows %v", got)
	}
}

func TestHistoryStartsWithTheLaterCreation(t *testing.T) {
	m := machine("team-a", "w", "ci", 105, uuid105)
	m.SetCreationTimestamp(metav1.Unix(1000, 0))
	for meta, want := range map[string]int64{"ctime=2000": 2000, "ctime=500": 1000, "": 1000} {
		if got := historyStart(m, map[string]any{"meta": meta}); got.Unix() != want {
			t.Errorf("%q: start %d, want %d", meta, got.Unix(), want)
		}
	}
}

func TestSinceDropsASingleRow(t *testing.T) {
	if got := since([]proxmox.Sample{{Time: 100}}, time.Unix(10, 0)); len(got) != 0 {
		t.Errorf("a row of unknown length was kept: %v", got)
	}
}

func TestPeaksOutsideTheRowsAreDropped(t *testing.T) {
	rows := []proxmox.Sample{{Time: 60, CPU: num(0.1)}, {Time: 120, CPU: num(0.2)}}
	peaks := matching(rows, []proxmox.Sample{{Time: 0, CPU: num(0.9)}, {Time: 60, CPU: num(0.5)}, {Time: 180, CPU: num(1)}})
	if got := summarize(rows, peaks)["cpu"].Max; got != 0.5 {
		t.Errorf("maximum %v, want the 0.5 the chart shows", got)
	}
}

func TestSummarizeUsesEveryRow(t *testing.T) {
	rows := []proxmox.Sample{{NetIn: num(600), CPU: num(0.1)}, {NetIn: num(0), CPU: num(0.3)}, {}, {NetIn: num(0)}}
	got := summarize(rows, []proxmox.Sample{{CPU: num(0.9)}, {}})
	if got["netIn"] != (Stats{Avg: 200, Max: 600}) || got["cpu"] != (Stats{Avg: 0.2, Max: 0.9}) {
		t.Errorf("stats %v", got)
	}
	if _, ok := got["mem"]; ok || len(got) != 2 {
		t.Errorf("a value nobody recorded has statistics: %v", got)
	}
}

func TestDownsample(t *testing.T) {
	rows := []proxmox.Sample{
		{Time: 0, CPU: num(1), Mem: num(4)}, {Time: 60, CPU: num(3)},
		{Time: 120}, {Time: 180},
		{Time: 240, CPU: num(5)},
	}
	peaks := []proxmox.Sample{{Time: 0, CPU: num(2)}, {Time: 60, CPU: num(9)}, {Time: 120}, {Time: 999, CPU: num(99)}}
	got := downsample(rows, peaks, 3)
	if len(got) != 3 || got[0].Time != 0 || got[1].Time != 120 || got[2].Time != 240 {
		t.Fatalf("points %+v", got)
	}
	if *got[0].CPU != 2 || *got[0].Mem != 4 || got[1].CPU != nil || *got[2].CPU != 5 {
		t.Errorf("points %+v", got)
	}
	if *got[0].CPUPeak != 9 || got[1].CPUPeak != nil || got[2].CPUPeak != nil {
		t.Errorf("peaks %+v", got)
	}
	if got := downsample(make([]proxmox.Sample, 1440), nil, maxPoints); len(got) != maxPoints {
		t.Errorf("a day gave %d points", len(got))
	}
	if got := downsample(nil, nil, maxPoints); got == nil || len(got) != 0 {
		t.Errorf("no rows gave %v, want an empty list", got)
	}
}
