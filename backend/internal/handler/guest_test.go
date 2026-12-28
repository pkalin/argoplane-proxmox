package handler

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkalin/argoplane-proxmox/backend/internal/prometheus"
)

var guestConfig = GuestConfig{ClusterLabel: "cluster", NodeExporterNodeLabel: "instance", KubeStateNodeLabel: "node"}

// fakeGuests answers the two queries of the guest data with fixed series.
type fakeGuests struct {
	queries          []string
	memory, requests []prometheus.Series
	err              error
}

func (f *fakeGuests) Query(_ context.Context, expr string) ([]prometheus.Series, error) {
	if strings.HasPrefix(expr, "sum by") {
		f.queries = append(f.queries, "requests "+expr)
		return f.requests, f.err
	}
	f.queries = append(f.queries, "memory "+expr)
	return f.memory, f.err
}

func (f *fakeGuests) QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]prometheus.Series, error) {
	return nil, errors.New("guest data has no history")
}

func series(value float64, labels ...string) prometheus.Series {
	l := map[string]string{}
	for i := 0; i < len(labels); i += 2 {
		l[labels[i]] = labels[i+1]
	}
	return prometheus.Series{Labels: l, Points: []prometheus.Point{{Value: value}}}
}

// oneAtATime runs the two queries one after the other, so the fake needs no
// lock.
type oneAtATime struct {
	q    Querier
	turn chan struct{}
}

func (o oneAtATime) Query(ctx context.Context, expr string) ([]prometheus.Series, error) {
	o.turn <- struct{}{}
	defer func() { <-o.turn }()
	return o.q.Query(ctx, expr)
}

func (o oneAtATime) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prometheus.Series, error) {
	return o.q.QueryRange(ctx, expr, start, end, step)
}

func useGuests(h *Handler, f *fakeGuests, cfg GuestConfig) {
	h.UseGuests(oneAtATime{q: f, turn: make(chan struct{}, 1)}, cfg)
}

func TestGuestData(t *testing.T) {
	f := &fakeGuests{
		memory: []prometheus.Series{
			series(8<<30, "__name__", memTotal, "instance", "worker-a"),
			series(5<<30, "__name__", memAvailable, "instance", "worker-a"),
		},
		requests: []prometheus.Series{series(1.5, "node", "worker-a", "resource", "cpu")},
	}
	h := newHandler(t, &fakePVE{uuid: map[int]string{105: uuid105}})
	useGuests(h, f, guestConfig)

	_, body := do(t, h.Machine, workerA, "argocd:team-a")
	guest, _ := body["guest"].(map[string]any)
	// The requests of memory have no series: unknown, not zero.
	if len(guest) != 2 || guest["memoryUsedBytes"] != float64(3<<30) || guest["cpuRequested"] != 1.5 {
		t.Errorf("guest %v", body["guest"])
	}
	slices.Sort(f.queries)
	want := []string{
		`memory max by (__name__, instance) ({__name__=~"node_memory_MemAvailable_bytes|node_memory_MemTotal_bytes",cluster="ci",instance=~"worker-a"})`,
		`requests sum by (node, resource) (max by (node, resource, uid, container) (kube_pod_container_resource_requests{cluster="ci",node=~"worker-a",resource=~"cpu|memory"})` +
			` and on (uid) (kube_pod_status_phase{cluster="ci",phase=~"Pending|Running|Unknown"} == 1))`,
	}
	if !slices.Equal(f.queries, want) {
		t.Errorf("queries %q", f.queries)
	}

	// Two queries for a whole cluster, and none for machines without a VM.
	f.queries = nil
	_, body = do(t, h.Cluster, clusterCI, "argocd:team-a")
	ms, _ := body["machines"].([]any)
	for _, m := range ms {
		row := m.(map[string]any)
		if (row["error"] == nil) != (row["guest"] != nil) {
			t.Errorf("row %v", row)
		}
	}
	if len(f.queries) != 2 || strings.Contains(strings.Join(f.queries, ""), "worker-new") {
		t.Errorf("queries %q", f.queries)
	}

	// A VM that is not the machine's gets nothing.
	f.queries = nil
	_, body = do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-b", "argocd:team-a")
	if body["guest"] != nil || len(f.queries) != 0 {
		t.Errorf("guest %v, queries %q", body["guest"], f.queries)
	}
}

func TestGuestDataWithPrometheusAsSource(t *testing.T) {
	vms := &fakeProm{}
	vms.vm("105", "worker-a", "pve-01")
	vms.node("pve-01", 1)
	h := seriesHandler(t, vms, "")
	f := &fakeGuests{err: errors.New("down")}
	useGuests(h, f, guestConfig)

	_, body := do(t, h.Machine, workerA, "argocd:team-a")
	guest, _ := body["guest"].(map[string]any)
	if body["error"] != nil || body["state"] != "running" || guest["error"] != queryFailed || len(guest) != 1 {
		t.Errorf("body %v", body)
	}
}

func TestGuestClusterValues(t *testing.T) {
	cfg := guestConfig
	cfg.ClusterValues = map[string]string{"team-a/ci": `prod"}`}
	f := &fakeGuests{}
	h := newHandler(t, &fakePVE{uuid: map[int]string{105: uuid105}})
	useGuests(h, f, cfg)
	do(t, h.Machine, workerA, "argocd:team-a")
	if len(f.queries) != 2 || !strings.Contains(f.queries[0], `cluster="prod\"}"`) {
		t.Errorf("queries %q", f.queries)
	}

	// The name of this cluster is the value of another one: nothing is read, and
	// the answer says why without naming the other cluster.
	cfg.ClusterValues = map[string]string{"team-a/other": "ci"}
	f.queries = nil
	useGuests(h, f, cfg)
	_, body := do(t, h.Machine, workerA, "argocd:team-a")
	guest, _ := body["guest"].(map[string]any)
	if guest["error"] != valueTaken || len(guest) != 1 || len(f.queries) != 0 {
		t.Errorf("guest %v, queries %q", body["guest"], f.queries)
	}
	cfg.ClusterValues = map[string]string{"team-a/ci": `prod"}`}

	for _, tc := range []struct {
		namespace, name, want string
		ok                    bool
	}{
		{"team-a", "ci", `prod"}`, true},
		{"team-b", "ci", "ci", true},
		{"team-b", `prod"}`, "", false},
	} {
		if got, ok := cfg.clusterValue(tc.namespace, tc.name); got != tc.want || ok != tc.ok {
			t.Errorf("%s/%s: %q %v", tc.namespace, tc.name, got, ok)
		}
	}
}
