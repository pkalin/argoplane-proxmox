package handler

// VM data from prometheus-pve-exporter, for a backend without a Proxmox API.
// The series carry no SMBIOS UUID: a VM counts as a machine's when
// pve_guest_info knows the machine's VM ID only under the machine's name and on
// one host. A replaced exporter pod leaves series that differ in instance beside
// the new ones for some minutes, so every query aggregates them away. Telling
// Proxmox clusters apart is therefore left to the selector: the cluster label of
// the series says where the exporter runs, not where the VM is.
// Every query is built here from values of the API server and of earlier
// answers, and is narrowed to the VMs and hosts it is about.

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/pkalin/argoplane-proxmox/backend/internal/prometheus"
)

// Querier is the part of the Prometheus client the handler uses.
type Querier interface {
	Query(ctx context.Context, expr string) ([]prometheus.Series, error)
	QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prometheus.Series, error)
}

// sourcePrometheus tells the UI that values Proxmox alone has are missing.
const sourcePrometheus = "prometheus"

const queryFailed = "Prometheus query failed"

type seriesSource struct {
	prom Querier
	// selector narrows the pve series to one Proxmox cluster.
	selector string
}

// NewFromPrometheus returns a Handler that reads VMs from the series of
// prometheus-pve-exporter. The selector, as returned by
// prometheus.ParseSelector, is added to every query.
func NewFromPrometheus(kube dynamic.Interface, prom Querier, selector string, auth *Authorizer) *Handler {
	return &Handler{kube: kube, series: &seriesSource{prom: prom, selector: selector}, auth: auth}
}

// selectorOf joins matchers and the configured selector.
func (s *seriesSource) selectorOf(matchers ...string) string {
	if s.selector != "" {
		matchers = append(matchers, s.selector)
	}
	return "{" + strings.Join(matchers, ",") + "}"
}

func guestID(vmid int) string { return "qemu/" + strconv.Itoa(vmid) }

// identify finds the VMs behind machines with one query. matched holds the
// indexes of the views whose VM was found; the other views carry the reason in
// Error and nothing read from Prometheus.
func (s *seriesSource) identify(ctx context.Context, objs []unstructured.Unstructured) (views []MachineView, matched []int) {
	views = make([]MachineView, len(objs))
	var claimed []int
	var ids []string
	for i := range objs {
		v, _, ok := claim(&objs[i])
		v.Source = sourcePrometheus
		views[i] = v
		if ok {
			claimed = append(claimed, i)
			ids = append(ids, guestID(v.VMID))
		}
	}
	if len(claimed) == 0 {
		return views, nil
	}
	// Not narrowed by name: a second VM with the same ID, for example on another
	// Proxmox cluster, would share the series of every other query.
	found, err := s.prom.Query(ctx, "max by (id, name, node, tags) (pve_guest_info"+s.selectorOf(prometheus.AnyOf("id", ids))+")")
	if err != nil {
		logFailure(err, "prometheus read of guests failed", "namespace", views[claimed[0]].Namespace)
		for _, i := range claimed {
			views[i].Error = queryFailed
		}
		return views, nil
	}
	guests := map[string][]map[string]string{}
	for _, g := range found {
		guests[g.Labels["id"]] = append(guests[g.Labels["id"]], g.Labels)
	}
	for _, i := range claimed {
		v := &views[i]
		switch g := guests[guestID(v.VMID)]; {
		case len(g) == 0:
			v.Error = "Prometheus has no VM with this ID"
		case differ(g, "name"):
			s.warnAmbiguous(v, "name")
			v.Error = "Prometheus has several names for this VM ID"
		case g[0]["name"] != v.Name:
			slog.Warn("vm name does not match the machine", "namespace", v.Namespace, "name", v.Name, "vmid", v.VMID)
			v.Error = "the VM with this ID is not this machine (its name differs)"
		case differ(g, "node"):
			s.warnAmbiguous(v, "node")
			v.Error = "Prometheus shows this VM on several hosts"
		default:
			v.Node, v.VMName, v.Tags = g[0]["node"], g[0]["name"], tagsOf(g)
			matched = append(matched, i)
		}
	}
	return views, matched
}

// differ tells whether the series do not agree on a label.
func differ(series []map[string]string, label string) bool {
	return slices.ContainsFunc(series, func(l map[string]string) bool { return l[label] != series[0][label] })
}

// warnAmbiguous tells the operator that two values of a label claim one VM ID,
// which lasts while a change reaches a replaced exporter, or for good when
// PROMETHEUS_PVE_SELECTOR lets in a second Proxmox cluster.
func (s *seriesSource) warnAmbiguous(v *MachineView, label string) {
	slog.Warn("pve_guest_info disagrees about a vm id; check PROMETHEUS_PVE_SELECTOR",
		"namespace", v.Namespace, "name", v.Name, "vmid", v.VMID, "label", label)
}

// tagsOf returns the tags of all series of a VM, which differ for some minutes
// after a change that came with a new exporter pod.
func tagsOf(series []map[string]string) []string {
	var out []string
	for _, l := range series {
		for _, tag := range splitTags(l["tags"]) {
			if !slices.Contains(out, tag) {
				out = append(out, tag)
			}
		}
	}
	return out
}

// stateMetrics are the values of the machine views, by series of the exporter.
var stateMetrics = []string{
	"pve_up", "pve_cpu_usage_ratio", "pve_cpu_usage_limit", "pve_memory_size_bytes", "pve_memory_usage_bytes",
	"pve_disk_size_bytes", "pve_uptime_seconds", "pve_lock_state", "pve_ha_state",
}

// snapshot holds the series of one instant query by metric and id.
type snapshot map[string][]prometheus.Series

// value returns the value of a metric, and false unless exactly one series has
// it: a missing or ambiguous value is unknown, never zero.
func (s snapshot) value(metric, id string) (float64, bool) {
	found := s[metric+" "+id]
	if len(found) != 1 {
		return 0, false
	}
	return found[0].Points[0].Value, true
}

// state returns the state label whose series is 1, as for locks and HA.
func (s snapshot) state(metric, id string) string {
	for _, series := range s[metric+" "+id] {
		if series.Points[0].Value == 1 {
			return series.Labels["state"]
		}
	}
	return ""
}

// views reads the VMs behind machines with two queries however many machines
// there are.
func (s *seriesSource) views(ctx context.Context, objs []unstructured.Unstructured) []MachineView {
	views, matched := s.identify(ctx, objs)
	if len(matched) == 0 {
		return views
	}
	var ids, nodes, named, renamed []string
	for _, i := range matched {
		ids = append(ids, guestID(views[i].VMID))
		// The answer of identify can be older than this query, so the values of a
		// VM count only while its ID has the machine's name alone.
		id := prometheus.Equal("id", guestID(views[i].VMID))
		named = append(named, "pve_guest_info"+s.selectorOf(id, prometheus.Equal("name", views[i].Name)))
		renamed = append(renamed, "pve_guest_info"+s.selectorOf(id, prometheus.NotEqual("name", views[i].Name)))
		if n := views[i].Node; n != "" && !slices.Contains(nodes, n) {
			nodes = append(nodes, n)
		}
	}
	slices.Sort(nodes)
	// Of the hosts only whether they are up is asked, and a host counts as up
	// only if every series of it says so. The two sides of or have other IDs.
	var hosts []string
	for _, n := range nodes {
		hosts = append(hosts, "node/"+n)
	}
	metrics := prometheus.AnyOf("__name__", stateMetrics)
	found, err := s.prom.Query(ctx, "min by (__name__, id) (pve_up"+s.selectorOf(prometheus.AnyOf("id", hosts))+")"+
		" or max by (__name__, id, state) ("+s.selectorOf(metrics, prometheus.AnyOf("id", ids))+
		" and on (id) ("+strings.Join(named, " or ")+") unless on (id) ("+strings.Join(renamed, " or ")+"))")
	if err != nil {
		logFailure(err, "prometheus read of state failed", "namespace", views[matched[0]].Namespace)
		for _, i := range matched {
			views[i].Error = queryFailed
		}
		return views
	}
	now := snapshot{}
	for _, series := range found {
		key := series.Labels["__name__"] + " " + series.Labels["id"]
		now[key] = append(now[key], series)
	}
	for _, i := range matched {
		views[i].setSeries(now)
	}
	return views
}

// setSeries fills in the state of a VM. The exporter reports the VMs of a host
// that stopped answering as not running, so the host has to be known to be up.
func (v *MachineView) setSeries(now snapshot) {
	id := guestID(v.VMID)
	up, okUp := now.value("pve_up", id)
	cpu, okCPU := now.value("pve_cpu_usage_ratio", id)
	cpus, okCPUs := now.value("pve_cpu_usage_limit", id)
	mem, okMem := now.value("pve_memory_usage_bytes", id)
	maxMem, okMax := now.value("pve_memory_size_bytes", id)
	hostUp, okHost := now.value("pve_up", "node/"+v.Node)
	if !okUp || !okCPU || !okCPUs || !okMem || !okMax || !okHost || hostUp != 1 {
		v.Error = "Prometheus has no current state of this VM"
		return
	}
	v.State = "stopped"
	if up == 1 {
		v.State = "running"
	}
	v.CPUUsage, v.CPUs, v.MemoryUsed, v.MemoryBytes = cpu, int(cpus), int64(mem), int64(maxMem)
	uptime, _ := now.value("pve_uptime_seconds", id)
	disk, _ := now.value("pve_disk_size_bytes", id)
	v.UptimeSec, v.RootDiskBytes = int64(uptime), int64(disk)
	v.Lock, v.HAState = now.state("pve_lock_state", id), now.state("pve_ha_state", id)
}
