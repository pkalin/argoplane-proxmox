package handler

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"

	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

const uuid105 = "8ee9eb8c-fa3e-4977-9dfe-04cce1953de3"

// bigCluster is the number of machines of the test cluster "big", more than
// the Cluster view reads at once.
const bigCluster = 3 * clusterWorkers

func app(name, destServer, destNs string, resourceNs ...string) *unstructured.Unstructured {
	var res []any
	for _, ns := range resourceNs {
		res = append(res, map[string]any{"group": "cluster.x-k8s.io", "kind": "MachineDeployment", "namespace": ns, "name": "x", "status": "Synced"})
	}
	res = append(res, map[string]any{"group": "argoproj.io", "kind": "Application", "namespace": "argocd", "name": "child", "status": "Synced"})
	for _, status := range []any{"OutOfSync", "Unknown", nil} {
		res = append(res, map[string]any{"group": "", "kind": "ConfigMap", "namespace": "team-b", "name": "only-in-git", "status": status})
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
		"metadata": map[string]any{"name": name, "namespace": "argocd"},
		"spec":     map[string]any{"destination": map[string]any{"server": destServer, "namespace": destNs}},
		"status":   map[string]any{"resources": res},
	}}
}

func machine(ns, name, cluster string, vmid int64, uuid string) *unstructured.Unstructured {
	spec := map[string]any{"pool": "k8s"}
	if vmid > 0 {
		spec["virtualMachineID"] = vmid
		spec["providerID"] = "proxmox://" + uuid
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "infrastructure.cluster.x-k8s.io/v1alpha2", "kind": "ProxmoxMachine",
		"metadata": map[string]any{"name": name, "namespace": ns, "labels": map[string]any{clusterNameLabel: cluster}},
		"spec":     spec,
		"status":   map[string]any{"proxmoxNode": "node1"},
	}}
}

// withProviderID replaces spec.providerID; nil removes it.
func withProviderID(m *unstructured.Unstructured, pid any) *unstructured.Unstructured {
	spec := m.Object["spec"].(map[string]any)
	if pid == nil {
		delete(spec, "providerID")
	} else {
		spec["providerID"] = pid
	}
	return m
}

type fakePVE struct {
	mu         sync.Mutex // the Cluster view calls from several goroutines
	calls      []string
	uuid       map[int]string
	state      string // of every VM in the list, "running" when empty
	configErr  error
	historyErr error
	peaksErr   error
	onConfig   func()
	// deadlines holds the time left on the context of each call; 0 means none.
	deadlines []time.Duration
}

func (f *fakePVE) record(ctx context.Context, call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	var left time.Duration
	if d, ok := ctx.Deadline(); ok {
		left = time.Until(d)
	}
	f.deadlines = append(f.deadlines, left)
}

func (f *fakePVE) resource(vmid int) proxmox.Resource {
	return proxmox.Resource{VMID: vmid, Type: "qemu", Node: "node2", Name: "worker", Pool: "k8s", Status: cmp.Or(f.state, "running"), Tags: "k8s;team-a"}
}

func (f *fakePVE) FindVM(ctx context.Context, vmid int) (*proxmox.Resource, error) {
	f.record(ctx, "find")
	if _, ok := f.uuid[vmid]; !ok {
		return nil, proxmox.ErrNotFound
	}
	r := f.resource(vmid)
	return &r, nil
}

func (f *fakePVE) VMs(ctx context.Context) ([]proxmox.Resource, error) {
	f.record(ctx, "list")
	var rows []proxmox.Resource
	for vmid := range f.uuid {
		rows = append(rows, f.resource(vmid))
	}
	return rows, nil
}

func (f *fakePVE) VMStatus(ctx context.Context, node string, vmid int) (*proxmox.Status, error) {
	f.record(ctx, "status "+node)
	return &proxmox.Status{Status: "running", QMPStatus: "running", CPUs: 4, CPU: 0.5, MaxMem: 8 << 30, Mem: 3 << 30, Uptime: 60}, nil
}

func (f *fakePVE) VMConfig(ctx context.Context, node string, vmid int) (map[string]any, error) {
	f.record(ctx, "config "+node)
	if f.onConfig != nil {
		f.onConfig()
	}
	if f.configErr != nil {
		return nil, f.configErr
	}
	return map[string]any{"cores": float64(4), "sockets": float64(1), "smbios1": "uuid=" + f.uuid[vmid], "scsi0": "local-lvm:vm-1-disk-0,size=40G"}, nil
}

func (f *fakePVE) VMHistory(ctx context.Context, node string, _ int, timeframe, cf string) ([]proxmox.Sample, error) {
	f.record(ctx, "history "+node+" "+timeframe+" "+cf)
	if cf == proxmox.Max {
		return nil, f.peaksErr
	}
	return []proxmox.Sample{{Time: 1700000000, CPU: num(0.5)}}, f.historyErr
}

func newHandler(t *testing.T, pve VMReader, opts ...Option) *Handler {
	t.Helper()
	scheme := runtime.NewScheme()
	gvrs := map[schema.GroupVersionResource]string{
		applicationGVR:    "ApplicationList",
		proxmoxMachineGVR: "ProxmoxMachineList",
	}
	objs := []runtime.Object{
		app("team-a", "https://kubernetes.default.svc", "team-a", "team-a"),
		app("other", "https://kubernetes.default.svc", "team-b"),
		app("remote", "https://10.0.0.1:6443", "team-a"),
		machine("team-a", "worker-a", "ci", 105, uuid105),
		machine("team-a", "worker-b", "ci", 106, "11111111-2222-3333-4444-555555555555"),
		machine("team-a", "worker-new", "ci", 0, ""),
		machine("team-b", "worker-s", "cluster-b", 107, uuid105),
		withProviderID(machine("team-a", "pid-unset", "nopid", 105, uuid105), nil),
		withProviderID(machine("team-a", "pid-empty", "nopid", 105, uuid105), ""),
		withProviderID(machine("team-a", "pid-bare", "nopid", 105, uuid105), "proxmox://"),
		withProviderID(machine("team-a", "pid-blank", "nopid", 105, uuid105), "proxmox://  "),
		withProviderID(machine("team-a", "pid-noscheme", "nopid", 105, uuid105), uuid105),
	}
	for i := range bigCluster {
		objs = append(objs, machine("team-a", fmt.Sprintf("big-%02d", i), "big", 105, uuid105))
	}
	dyn := dynfake.NewSimpleDynamicClientWithCustomListKinds(scheme, gvrs, objs...)
	opts = append([]Option{WithCluster("in-cluster", "https://kubernetes.default.svc"), WithApplicationNamespaces("argocd")}, opts...)
	return New(dyn, pve, NewAuthorizer(dyn, opts...))
}

func do(t *testing.T, fn http.HandlerFunc, target, appHeader string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	if appHeader != "" {
		r.Header.Set("Argocd-Application-Name", appHeader)
	}
	w := httptest.NewRecorder()
	fn(w, r)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v: %s", err, w.Body)
	}
	return w, body
}

func TestMachineShowsVM(t *testing.T) {
	pve := &fakePVE{uuid: map[int]string{105: uuid105}}
	h := newHandler(t, pve)
	w, body := do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-a", "argocd:team-a")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if body["node"] != "node2" || body["expectedNode"] != "node1" || body["state"] != "running" ||
		body["vmid"] != float64(105) || body["memoryBytes"] != float64(8<<30) || body["cores"] != float64(4) {
		t.Errorf("body = %v", body)
	}
	if disks, _ := body["disks"].([]any); len(disks) != 1 {
		t.Errorf("disks = %v", body["disks"])
	}
	// Status and config are read on the node Proxmox reports, not the stale one.
	if strings.Join(pve.calls, ",") != "find,config node2,status node2" {
		t.Errorf("calls = %v", pve.calls)
	}
}

func TestMachineRefusals(t *testing.T) {
	cases := []struct {
		name, target, header string
		want                 int
	}{
		{"no proxy header", "/api/v1/machine?namespace=team-a&name=worker-a", "", http.StatusForbidden},
		{"namespace of another app", "/api/v1/machine?namespace=team-b&name=worker-s", "argocd:team-a", http.StatusForbidden},
		{"app on another cluster", "/api/v1/machine?namespace=team-a&name=worker-a", "argocd:remote", http.StatusForbidden},
		{"app in another namespace", "/api/v1/machine?namespace=team-a&name=worker-a", "team:team-a", http.StatusForbidden},
		{"unknown app", "/api/v1/machine?namespace=team-a&name=worker-a", "argocd:nope", http.StatusForbidden},
		{"bad namespace", "/api/v1/machine?namespace=Tenant_ci&name=worker-a", "argocd:team-a", http.StatusBadRequest},
		{"bad name", "/api/v1/machine?namespace=team-a&name=../x", "argocd:team-a", http.StatusBadRequest},
		{"app header without a namespace", "/api/v1/machine?namespace=team-a&name=worker-a", "team-a", http.StatusForbidden},
		{"app header with a bad name", "/api/v1/machine?namespace=team-a&name=worker-a", "argocd:a:b", http.StatusForbidden},
		{"namespace of a child Application", "/api/v1/machine?namespace=argocd&name=worker-a", "argocd:team-a", http.StatusForbidden},
		{"missing machine", "/api/v1/machine?namespace=team-a&name=ghost", "argocd:team-a", http.StatusNotFound},
		{"vmid in query is ignored", "/api/v1/machine?namespace=team-a&name=ghost&vmid=105", "argocd:team-a", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pve := &fakePVE{uuid: map[int]string{105: uuid105, 107: uuid105}}
			h := newHandler(t, pve)
			w, _ := do(t, h.Machine, tc.target, tc.header)
			if w.Code != tc.want {
				t.Errorf("status %d, want %d: %s", w.Code, tc.want, w.Body)
			}
			if len(pve.calls) != 0 {
				t.Errorf("Proxmox called on refusal: %v", pve.calls)
			}
		})
	}
}

func TestNamespacePattern(t *testing.T) {
	pve := &fakePVE{uuid: map[int]string{105: uuid105}}
	h := newHandler(t, pve, WithNamespacePattern(regexp.MustCompile(`^clusters-`)))
	w, _ := do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-a", "argocd:team-a")
	if w.Code != http.StatusForbidden || len(pve.calls) != 0 {
		t.Errorf("status %d calls %v", w.Code, pve.calls)
	}
}

func TestMachineUUIDMismatchHidesVM(t *testing.T) {
	// VM 106 exists but carries another UUID: the ID was reused.
	pve := &fakePVE{uuid: map[int]string{106: uuid105}}
	h := newHandler(t, pve)
	w, body := do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-b", "argocd:team-a")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	if body["error"] == nil || body["node"] != nil || body["vmName"] != nil || body["state"] != nil || body["disks"] != nil {
		t.Errorf("mismatched VM leaked: %v", body)
	}
	for _, c := range pve.calls {
		if strings.HasPrefix(c, "status") {
			t.Errorf("status read after UUID mismatch")
		}
	}
}

func TestMachineWithoutVMAndHiddenVM(t *testing.T) {
	pve := &fakePVE{uuid: map[int]string{}}
	h := newHandler(t, pve)
	_, body := do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-new", "argocd:team-a")
	if body["error"] != "the machine has no VM yet" || len(pve.calls) != 0 {
		t.Errorf("body %v calls %v", body, pve.calls)
	}
	_, body = do(t, h.Machine, "/api/v1/machine?namespace=team-a&name=worker-a", "argocd:team-a")
	if e, _ := body["error"].(string); !strings.Contains(e, "no VM with this ID") {
		t.Errorf("body %v", body)
	}
}

func TestClusterListsItsMachines(t *testing.T) {
	pve := &fakePVE{uuid: map[int]string{105: uuid105}}
	h := newHandler(t, pve)
	w, body := do(t, h.Cluster, "/api/v1/cluster?namespace=team-a&name=ci", "argocd:team-a")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	ms, _ := body["machines"].([]any)
	if len(ms) != 3 {
		t.Fatalf("machines = %v", body["machines"])
	}
	names := []string{}
	for _, m := range ms {
		names = append(names, m.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "worker-a,worker-b,worker-new" {
		t.Errorf("names = %v", names)
	}
	w, _ = do(t, h.Cluster, "/api/v1/cluster?namespace=team-b&name=cluster-b", "argocd:team-a")
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-team cluster status %d", w.Code)
	}
}

// without a VM source a machine still shows what Kubernetes knows.
func TestNoVMSource(t *testing.T) {
	h := newHandler(t, NoVMSource{})
	for _, fn := range []http.HandlerFunc{h.Machine, h.History} {
		w, body := do(t, fn, "/api/v1/machine?namespace=team-a&name=worker-a&range=day", "argocd:team-a")
		if w.Code != http.StatusOK || body["error"] != errNoVMSource.Error() || body["node"] != nil {
			t.Errorf("status %d body %v", w.Code, body)
		}
	}
}
