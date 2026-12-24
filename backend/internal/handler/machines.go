package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/pkalin/argoplane-proxmox/backend/internal/cache"
	"github.com/pkalin/argoplane-proxmox/backend/internal/limit"
	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

var proxmoxMachineGVR = schema.GroupVersionResource{
	Group:    "infrastructure.cluster.x-k8s.io",
	Version:  "v1alpha2",
	Resource: "proxmoxmachines",
}

// clusterNameLabel is set by Cluster API on every machine of a cluster.
const clusterNameLabel = "cluster.x-k8s.io/cluster-name"

// Labels Cluster API copies from a Machine to its ProxmoxMachine.
const (
	controlPlaneLabel     = "cluster.x-k8s.io/control-plane"
	controlPlaneNameLabel = "cluster.x-k8s.io/control-plane-name"
	deploymentNameLabel   = "cluster.x-k8s.io/deployment-name"
)

// maxMachines bounds the Cluster view, which costs one Proxmox call per VM and
// one for the VM list.
const maxMachines = 50

// clusterWorkers is how many machines of the Cluster view are read at once.
const clusterWorkers = 5

// RequestTimeout bounds one request, Kubernetes and Proxmox calls together.
// It stays below the server's 60s WriteTimeout, which only closes the socket
// and does not cancel the request context.
const RequestTimeout = 45 * time.Second

// VMReader is the read-only part of the Proxmox client the handler uses.
type VMReader interface {
	VMs(ctx context.Context) ([]proxmox.Resource, error)
	VMStatus(ctx context.Context, node string, vmid int) (*proxmox.Status, error)
	VMConfig(ctx context.Context, node string, vmid int) (map[string]any, error)
	VMHistory(ctx context.Context, node string, vmid int, timeframe, cf string) ([]proxmox.Sample, error)
}

// MachineView is what the Proxmox tab shows for one ProxmoxMachine.
type MachineView struct {
	Namespace  string `json:"namespace"`
	Name       string `json:"name"`
	VMID       int    `json:"vmid,omitempty"`
	ProviderID string `json:"providerID,omitempty"`
	// ExpectedNode is the node CAPMOX recorded; Node is where Proxmox says
	// the VM runs now.
	ExpectedNode string `json:"expectedNode,omitempty"`
	ControlPlane bool   `json:"controlPlane,omitempty"`
	// Group is the control plane or MachineDeployment the machine belongs to.
	Group string `json:"group,omitempty"`
	// Addresses are the IP addresses in the ProxmoxMachine status.
	Addresses []string `json:"addresses,omitempty"`

	Node        string         `json:"node,omitempty"`
	VMName      string         `json:"vmName,omitempty"`
	Pool        string         `json:"pool,omitempty"`
	Tags        []string       `json:"tags,omitempty"`
	State       string         `json:"state,omitempty"`
	QMPStatus   string         `json:"qmpStatus,omitempty"`
	Lock        string         `json:"lock,omitempty"`
	UptimeSec   int64          `json:"uptimeSeconds,omitempty"`
	CPUs        int            `json:"cpus,omitempty"`
	Sockets     int            `json:"sockets,omitempty"`
	Cores       int            `json:"cores,omitempty"`
	CPUType     string         `json:"cpuType,omitempty"`
	CPUUsage    float64        `json:"cpuUsage"`
	MemoryBytes int64          `json:"memoryBytes,omitempty"`
	MemoryUsed  int64          `json:"memoryUsedBytes,omitempty"`
	Disks       []proxmox.Disk `json:"disks,omitempty"`

	// Set when the data comes from Prometheus, which has no disk list but the
	// size of the root disk, and knows the HA state.
	Source        string `json:"source,omitempty"`
	RootDiskBytes int64  `json:"rootDiskBytes,omitempty"`
	HAState       string `json:"haState,omitempty"`

	// Guest is set when the backend has Prometheus and the VM was read.
	Guest *GuestView `json:"guest,omitempty"`

	// Error is set when the VM could not be read; the fields above that came
	// from Kubernetes are still filled.
	Error string `json:"error,omitempty"`
}

// ClusterView lists the VMs behind the machines of one Cluster API cluster.
type ClusterView struct {
	Namespace string        `json:"namespace"`
	Cluster   string        `json:"cluster"`
	Machines  []MachineView `json:"machines"`
	Truncated bool          `json:"truncated,omitempty"`
	// Source is set when the data comes from Prometheus.
	Source string `json:"source,omitempty"`
}

// Handler serves the Proxmox tab. It reads VMs from pve, or from series when it
// has no Proxmox API.
type Handler struct {
	kube   dynamic.Interface
	pve    VMReader
	series *seriesSource
	auth   *Authorizer
	// cache keeps the reads from Proxmox; nil reads every time.
	cache *cache.Cache
	// lists numbers the reads of the VM list.
	lists atomic.Int64
	// guests is nil without Prometheus.
	guests *guestSource
}

// New returns a Handler.
func New(kube dynamic.Interface, pve VMReader, auth *Authorizer) *Handler {
	return &Handler{kube: kube, pve: pve, auth: auth}
}

// withLimits gives the request context the RequestTimeout deadline and the user
// whose limit of Proxmox calls it counts against.
func withLimits(r *http.Request) (*http.Request, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(r.Context(), RequestTimeout)
	ctx = limit.WithUser(ctx, r.Header.Get("Argocd-Username"))
	return r.WithContext(ctx), cancel
}

// Machine handles GET /api/v1/machine?namespace=&name= for a ProxmoxMachine.
func (h *Handler) Machine(w http.ResponseWriter, r *http.Request) {
	r, cancel := withLimits(r)
	defer cancel()
	ns, name := r.URL.Query().Get("namespace"), r.URL.Query().Get("name")
	if !h.auth.Authorize(w, r, ns, name) {
		return
	}
	auditLog(r, "proxmox.machine", ns, name)
	obj, ok := h.machine(w, r, ns, name)
	if !ok {
		return
	}
	objs := []unstructured.Unstructured{*obj}
	var views []MachineView
	if h.series != nil {
		views = h.series.views(r.Context(), objs)
	} else {
		views = []MachineView{h.view(r.Context(), obj)}
	}
	h.addGuests(r.Context(), objs, views)
	WriteJSON(w, views[0])
}

// machine reads a ProxmoxMachine. On failure it has written the response.
func (h *Handler) machine(w http.ResponseWriter, r *http.Request, ns, name string) (*unstructured.Unstructured, bool) {
	obj, err := h.kube.Resource(proxmoxMachineGVR).Namespace(ns).Get(r.Context(), name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			WriteError(w, http.StatusNotFound, "proxmoxmachine not found")
			return nil, false
		}
		logFailure(err, "get proxmoxmachine", "namespace", ns, "name", name)
		WriteError(w, http.StatusBadGateway, "could not read the proxmoxmachine")
		return nil, false
	}
	return obj, true
}

// Cluster handles GET /api/v1/cluster?namespace=&name= for a Cluster API
// Cluster: every ProxmoxMachine labelled with its name.
func (h *Handler) Cluster(w http.ResponseWriter, r *http.Request) {
	r, cancel := withLimits(r)
	defer cancel()
	ns, name := r.URL.Query().Get("namespace"), r.URL.Query().Get("name")
	if !h.auth.Authorize(w, r, ns, name) {
		return
	}
	auditLog(r, "proxmox.cluster", ns, name)
	items, truncated, ok := h.clusterMachines(w, r, ns, name)
	if !ok {
		return
	}
	ctx := r.Context()
	out := ClusterView{Namespace: ns, Cluster: name, Machines: make([]MachineView, len(items)), Truncated: truncated}
	if h.series != nil {
		out.Source = sourcePrometheus
		out.Machines = h.series.views(ctx, items)
		h.addGuests(ctx, items, out.Machines)
		WriteJSON(w, out)
		return
	}
	reads := h.kept(ctx)
	eachMachine(len(items), func(i int) {
		if ctx.Err() != nil {
			out.Machines[i] = kubeView(&items[i])
			out.Machines[i].Error = outOfTime
			return
		}
		out.Machines[i] = h.row(ctx, &items[i], reads)
	})
	h.addGuests(ctx, items, out.Machines)
	WriteJSON(w, out)
}

const outOfTime = "not read: the request deadline passed"

// clusterMachines lists the ProxmoxMachines of a cluster, at most maxMachines.
// The control plane comes first, so that its placement stays complete. On
// failure it has written the response.
func (h *Handler) clusterMachines(w http.ResponseWriter, r *http.Request, ns, name string) (items []unstructured.Unstructured, truncated, ok bool) {
	if len(name) > 63 { // the name is a label value here, which is shorter
		WriteError(w, http.StatusBadRequest, "invalid name")
		return nil, false, false
	}
	list, err := h.kube.Resource(proxmoxMachineGVR).Namespace(ns).List(r.Context(), metav1.ListOptions{
		LabelSelector: clusterNameLabel + "=" + name,
	})
	if err != nil {
		logFailure(err, "list proxmoxmachines", "namespace", ns, "cluster", name)
		WriteError(w, http.StatusBadGateway, "could not list proxmoxmachines")
		return nil, false, false
	}
	items = list.Items
	sort.Slice(items, func(i, j int) bool {
		a, _ := role(items[i].GetLabels())
		b, _ := role(items[j].GetLabels())
		if a != b {
			return a
		}
		return items[i].GetName() < items[j].GetName()
	})
	if len(items) > maxMachines {
		return items[:maxMachines], true, true
	}
	return items, false, true
}

// eachMachine calls read for 0 to n-1, clusterWorkers at a time, and waits.
func eachMachine(n int, read func(i int)) {
	slots := make(chan struct{}, clusterWorkers)
	var wg sync.WaitGroup
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			read(i)
		})
	}
	wg.Wait()
}

// identifiedVM is a VM whose UUID matched the machine's providerID.
type identifiedVM struct {
	res  *proxmox.Resource
	cfg  map[string]any
	uuid string
}

// errOtherVM means the VM ID went to another VM.
var errOtherVM = errors.New("vm uuid differs from providerID")

const otherVM = "the VM with this ID is not this machine (UUID differs from providerID)"

// kubeView holds what the ProxmoxMachine alone tells about a machine.
func kubeView(obj *unstructured.Unstructured) MachineView {
	v := MachineView{Namespace: obj.GetNamespace(), Name: obj.GetName(), Addresses: addresses(obj)}
	v.ControlPlane, v.Group = role(obj.GetLabels())
	return v
}

// claim reads what a ProxmoxMachine says about its VM: the VM ID, which comes
// from the object in the API server and never from the browser, and the UUID of
// its providerID. A machine without both is not looked up at all, and the view
// carries the reason in Error.
func claim(obj *unstructured.Unstructured) (v MachineView, uuid string, ok bool) {
	v = kubeView(obj)
	vmid, found, err := unstructured.NestedInt64(obj.Object, "spec", "virtualMachineID")
	if err != nil || !found || vmid <= 0 {
		v.Error = "the machine has no VM yet"
		return v, "", false
	}
	v.VMID = int(vmid)
	v.ProviderID, _, _ = unstructured.NestedString(obj.Object, "spec", "providerID")
	v.ExpectedNode, _, _ = unstructured.NestedString(obj.Object, "status", "proxmoxNode")
	uuid, ok = strings.CutPrefix(v.ProviderID, "proxmox://")
	uuid = strings.ToLower(strings.TrimSpace(uuid))
	if !ok || uuid == "" {
		// Without the UUID nothing proves the VM with this ID is this
		// machine's, so no source is asked.
		v.Error = "the machine has no providerID yet"
		return v, "", false
	}
	return v, uuid, true
}

// identify finds the VM behind a ProxmoxMachine in the Proxmox API. The VM must
// carry the machine's providerID UUID, so a reused VM ID never shows another
// VM. Without a VM the view carries the reason in Error, and nothing read from
// Proxmox.
func (h *Handler) identify(ctx context.Context, obj *unstructured.Unstructured, reads vmReads) (MachineView, *identifiedVM) {
	v, want, ok := claim(obj)
	if !ok {
		return v, nil
	}

	res, err := reads.find(ctx, v.VMID)
	if err != nil {
		v.Error = pveError(err, v)
		return v, nil
	}
	cfg, err := reads.config(ctx, res, v.VMID)
	if err != nil {
		v.Error = pveError(err, v)
		return v, nil
	}
	if proxmox.SMBIOSUUID(cfg) != want {
		// Show nothing about a VM that is not this machine's.
		slog.Warn("vm uuid does not match providerID", "namespace", v.Namespace, "name", v.Name, "vmid", v.VMID)
		v.Error = otherVM
		return v, nil
	}
	// A configuration of another name than the row is not of the same moment.
	if name := proxmox.String(cfg, "name"); name != "" && name != res.Name {
		v.Error = "the VM changed while it was read"
		return v, nil
	}
	return v, &identifiedVM{res: res, cfg: cfg, uuid: want}
}

// view reads the VM behind a ProxmoxMachine, with its live state. Nothing of it
// comes from the cache: identity and state must be of the same moment.
func (h *Handler) view(ctx context.Context, obj *unstructured.Unstructured) MachineView {
	v, vm := h.identify(ctx, obj, h.fresh())
	if vm == nil {
		return v
	}
	v.describe(vm)
	st, err := h.pve.VMStatus(ctx, vm.res.Node, v.VMID)
	if err != nil {
		v.Error = pveError(err, v)
		return v
	}
	v.setLive(st)
	return v
}

// row is view for the Cluster view: the state comes from the VM list, which
// Proxmox updates every few seconds, so it costs no call of its own.
func (h *Handler) row(ctx context.Context, obj *unstructured.Unstructured, reads vmReads) MachineView {
	v, vm := h.identify(ctx, obj, reads)
	if vm == nil {
		return v
	}
	v.describe(vm)
	st := vm.res.Live()
	if st == nil {
		v.Error = "Proxmox has no current state of this VM"
		return v
	}
	v.setLive(st)
	return v
}

// describe fills in what the VM list and the configuration say about a VM.
func (v *MachineView) describe(vm *identifiedVM) {
	res, cfg := vm.res, vm.cfg
	v.Node, v.VMName, v.Pool, v.State = res.Node, res.Name, res.Pool, res.Status
	v.Tags = splitTags(res.Tags)
	v.Sockets = proxmox.Int(cfg, "sockets", 1)
	v.Cores = proxmox.Int(cfg, "cores", 1)
	v.CPUType = proxmox.String(cfg, "cpu")
	v.Disks = proxmox.Disks(cfg)
}

func (v *MachineView) setLive(st *proxmox.Status) {
	v.State, v.QMPStatus, v.Lock = st.Status, st.QMPStatus, st.Lock
	v.UptimeSec, v.CPUs, v.CPUUsage = st.Uptime, int(st.CPUs), st.CPU
	v.MemoryBytes, v.MemoryUsed = st.MaxMem, st.Mem
}

// splitTags splits the tags of a VM, nil when it has none.
func splitTags(tags string) []string {
	if tags == "" {
		return nil
	}
	return strings.FieldsFunc(tags, func(r rune) bool { return r == ';' || r == ',' || r == ' ' })
}

// role reads whether a machine is a control plane machine and which group it
// belongs to. The control plane label counts by presence; its value is empty.
func role(labels map[string]string) (controlPlane bool, group string) {
	if _, ok := labels[controlPlaneLabel]; ok {
		return true, labels[controlPlaneNameLabel]
	}
	return false, labels[deploymentNameLabel]
}

// addresses returns the IP addresses of the ProxmoxMachine status, without
// host names and duplicates.
func addresses(obj *unstructured.Unstructured) []string {
	items, _, _ := unstructured.NestedSlice(obj.Object, "status", "addresses")
	var out []string
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := m["type"].(string)
		addr, _ := m["address"].(string)
		if addr != "" && (kind == "InternalIP" || kind == "ExternalIP") && !slices.Contains(out, addr) {
			out = append(out, addr)
		}
	}
	return out
}

func pveError(err error, v MachineView) string {
	if errors.Is(err, errOtherVM) {
		return otherVM
	}
	if errors.Is(err, proxmox.ErrNotFound) {
		return "Proxmox shows no VM with this ID to the read-only token"
	}
	logFailure(err, "proxmox read failed", "namespace", v.Namespace, "name", v.Name, "vmid", v.VMID)
	return "Proxmox API read failed"
}
