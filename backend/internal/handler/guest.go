package handler

// What the workload cluster itself reports about its nodes: the memory in use
// from node_exporter and the requests of its pods from kube-state-metrics, both
// read from Prometheus. A node is matched by the label value of its cluster and
// by its name, which is the name of the machine.

import (
	"context"
	"log/slog"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/pkalin/argoplane-proxmox/backend/internal/prometheus"
)

// GuestConfig says how the series of the workload clusters are labelled.
type GuestConfig struct {
	// ClusterLabel names the label that says which cluster a series is from.
	ClusterLabel string
	// NodeExporterNodeLabel and KubeStateNodeLabel name the label that says
	// which node, on node_exporter and on kube-state-metrics series.
	NodeExporterNodeLabel string
	KubeStateNodeLabel    string
	// ClusterValues holds the value of ClusterLabel by namespace/name of a
	// Cluster. A cluster without an entry has its own name.
	ClusterValues map[string]string
}

// clusterValue is the label value of a Cluster. A cluster without an entry whose
// name is the value of another one has none, so that it cannot read its series.
func (c GuestConfig) clusterValue(namespace, name string) (string, bool) {
	if v, ok := c.ClusterValues[namespace+"/"+name]; ok {
		return v, true
	}
	for _, v := range c.ClusterValues {
		if v == name {
			return "", false
		}
	}
	return name, true
}

// GuestView is what the workload cluster reports about a machine's node. A value
// without a series is unknown and left out, never zero.
type GuestView struct {
	// MemoryUsed is MemTotal less MemAvailable.
	MemoryUsed *int64 `json:"memoryUsedBytes,omitempty"`
	// The requests of the containers of the pods that have not finished.
	MemoryRequested *int64   `json:"memoryRequestedBytes,omitempty"`
	CPURequested    *float64 `json:"cpuRequested,omitempty"`
	Error           string   `json:"error,omitempty"`
}

type guestSource struct {
	prom Querier
	cfg  GuestConfig
}

// UseGuests makes the Handler add what the workload clusters report to the
// machines it has identified.
func (h *Handler) UseGuests(prom Querier, cfg GuestConfig) {
	h.guests = &guestSource{prom: prom, cfg: cfg}
}

// valueTaken is shown for a cluster whose name is the label value of another one.
// It does not name the other cluster, which the user may not be allowed to see.
const valueTaken = "PROMETHEUS_CLUSTER_VALUES gives the name of this cluster to another one, so nothing is read for it"

const (
	memTotal     = "node_memory_MemTotal_bytes"
	memAvailable = "node_memory_MemAvailable_bytes"
)

// addGuests fills in Guest of every view whose VM was read. objs are the
// machines of the views, all of one cluster. It costs two queries.
func (h *Handler) addGuests(ctx context.Context, objs []unstructured.Unstructured, views []MachineView) {
	if h.guests == nil {
		return
	}
	var names []string
	var found []*MachineView
	for i := range views {
		if views[i].Error == "" {
			views[i].Guest = &GuestView{}
			found = append(found, &views[i])
			names = append(names, views[i].Name)
		}
	}
	if len(found) == 0 {
		return
	}
	namespace, cluster := objs[0].GetNamespace(), objs[0].GetLabels()[clusterNameLabel]
	if cluster == "" {
		return
	}
	value, ok := h.guests.cfg.clusterValue(namespace, cluster)
	if !ok {
		slog.Warn("cluster name is the label value of another cluster; add it to PROMETHEUS_CLUSTER_VALUES",
			"namespace", namespace, "cluster", cluster)
		for _, v := range found {
			v.Guest.Error = valueTaken
		}
		return
	}
	h.guests.read(ctx, value, names, found)
}

// read asks for the series of the named nodes of one cluster. max joins the
// series a replaced exporter leaves beside the new ones.
func (g *guestSource) read(ctx context.Context, cluster string, names []string, views []*MachineView) {
	in := prometheus.Equal(g.cfg.ClusterLabel, cluster)
	node, ksm := g.cfg.NodeExporterNodeLabel, g.cfg.KubeStateNodeLabel
	queries := []string{
		"max by (__name__, " + node + ") ({" + prometheus.AnyOf("__name__", []string{memAvailable, memTotal}) +
			"," + in + "," + prometheus.AnyOf(node, names) + "})",
		"sum by (" + ksm + ", resource) (max by (" + ksm + ", resource, uid, container) (kube_pod_container_resource_requests{" +
			in + "," + prometheus.AnyOf(ksm, names) + "," + prometheus.AnyOf("resource", []string{"cpu", "memory"}) + "})" +
			" and on (uid) (kube_pod_status_phase{" + in + "," +
			prometheus.AnyOf("phase", []string{"Pending", "Running", "Unknown"}) + "} == 1))",
	}
	got := make([][]prometheus.Series, len(queries))
	errs := make([]error, len(queries))
	eachMachine(len(queries), func(i int) { got[i], errs[i] = g.prom.Query(ctx, queries[i]) })
	for _, err := range errs {
		if err != nil {
			logFailure(err, "prometheus read of guest data failed", "cluster", cluster)
			for _, v := range views {
				v.Guest.Error = queryFailed
			}
			break
		}
	}

	value := func(series []prometheus.Series, label, want, nodeLabel, name string) (float64, bool) {
		i := slices.IndexFunc(series, func(s prometheus.Series) bool {
			return s.Labels[label] == want && s.Labels[nodeLabel] == name
		})
		if i < 0 {
			return 0, false
		}
		return series[i].Points[0].Value, true
	}
	for _, v := range views {
		total, okTotal := value(got[0], "__name__", memTotal, node, v.Name)
		available, okAvailable := value(got[0], "__name__", memAvailable, node, v.Name)
		if okTotal && okAvailable {
			used := int64(total - available)
			v.Guest.MemoryUsed = &used
		}
		if mem, ok := value(got[1], "resource", "memory", ksm, v.Name); ok {
			bytes := int64(mem)
			v.Guest.MemoryRequested = &bytes
		}
		if cpu, ok := value(got[1], "resource", "cpu", ksm, v.Name); ok {
			v.Guest.CPURequested = &cpu
		}
	}
}
