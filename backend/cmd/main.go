// Command proxmox-backend serves the ArgoPlane Proxmox tab: the Proxmox VM
// behind each Cluster API ProxmoxMachine, read-only.
package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/kelseyhightower/envconfig"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/pkalin/argoplane-proxmox/backend/internal/cache"
	"github.com/pkalin/argoplane-proxmox/backend/internal/handler"
	"github.com/pkalin/argoplane-proxmox/backend/internal/prometheus"
	"github.com/pkalin/argoplane-proxmox/backend/internal/proxmox"
)

// Config is read from the environment.
type Config struct {
	Port     string `envconfig:"PORT" default:"8087"`
	LogLevel string `envconfig:"LOG_LEVEL" default:"info"`

	// The cluster this backend reads ProxmoxMachines from (the CAPI
	// management cluster). Applications that deploy elsewhere are refused.
	ClusterName   string `envconfig:"CLUSTER_NAME"`
	ClusterServer string `envconfig:"CLUSTER_SERVER"`
	// Comma-separated namespaces Applications may live in. Empty means
	// ARGOCD_NAMESPACE, or the backend's own namespace when that is unset too.
	ApplicationNamespaces string `envconfig:"APPLICATION_NAMESPACES"`
	ArgocdNamespace       string `envconfig:"ARGOCD_NAMESPACE"`
	// Optional pattern every requested namespace must match, such as ^clusters-.
	NamespacePattern string `envconfig:"NAMESPACE_PATTERN"`

	// VM data comes from the Proxmox API when PROXMOX_URL is set. At least one
	// of PROXMOX_URL and PROMETHEUS_URL must be.
	ProxmoxURL         string `envconfig:"PROXMOX_URL"`
	ProxmoxTokenID     string `envconfig:"PROXMOX_TOKEN_ID"`
	ProxmoxTokenSecret string `envconfig:"PROXMOX_TOKEN_SECRET"`
	// PEM file with the CA that signed the Proxmox API certificate. Empty
	// means the system roots.
	ProxmoxCAFile string `envconfig:"PROXMOX_CA_FILE"`
	// The same CA as PEM text, for deployments that cannot mount a file. It
	// is added to PROXMOX_CA_FILE when both are set.
	ProxmoxCAPEM string `envconfig:"PROXMOX_CA_PEM"`

	// Base URL of the Prometheus query API, with its path prefix if it has one,
	// such as http://mimir-gateway/prometheus.
	PrometheusURL string `envconfig:"PROMETHEUS_URL"`
	// Sent as X-Scope-OrgID, the tenant in Mimir.
	PrometheusOrgID string `envconfig:"PROMETHEUS_ORG_ID"`
	// File with a bearer token, read for every query. Needs https.
	PrometheusTokenFile string `envconfig:"PROMETHEUS_TOKEN_FILE"`
	// PEM file with the CA that signed the Prometheus certificate. Empty means
	// the system roots.
	PrometheusCAFile string `envconfig:"PROMETHEUS_CA_FILE"`
	// Label matchers added to every query for pve series, such as
	// job="monitoring/pve-exporter". Needed when one Prometheus holds several
	// Proxmox clusters.
	PrometheusPVESelector string `envconfig:"PROMETHEUS_PVE_SELECTOR"`
	// The labels of the node_exporter and kube-state-metrics series of the
	// workload clusters, from which guest data comes.
	PrometheusClusterLabel      string `envconfig:"PROMETHEUS_CLUSTER_LABEL" default:"cluster"`
	PrometheusNodeExporterLabel string `envconfig:"PROMETHEUS_NODE_EXPORTER_NODE_LABEL" default:"instance"`
	PrometheusKubeStateLabel    string `envconfig:"PROMETHEUS_KUBE_STATE_METRICS_NODE_LABEL" default:"node"`
	// Comma-separated namespace/name=value for Clusters whose value of the
	// cluster label is not their name.
	PrometheusClusterValues string `envconfig:"PROMETHEUS_CLUSTER_VALUES"`

	// How long a read from Proxmox or Prometheus is used again. 0 turns the
	// cache off.
	CacheTTL time.Duration `envconfig:"CACHE_TTL" default:"10s"`
}

// cacheSize bounds the cache, counted in VMs, history rows, series and points,
// each a few hundred bytes at most.
const cacheSize = 100_000

// sources builds the clients of the configured data sources. At least one of
// them is not nil when there is no error.
func sources(cfg Config) (*proxmox.Client, *prometheus.Client, error) {
	if cfg.ProxmoxURL == "" && cfg.PrometheusURL == "" {
		return nil, nil, errors.New("set PROXMOX_URL, PROMETHEUS_URL or both")
	}

	var pve *proxmox.Client
	switch {
	case cfg.ProxmoxURL != "":
		roots, err := rootCAs(cfg.ProxmoxCAFile, cfg.ProxmoxCAPEM)
		if err != nil {
			return nil, nil, err
		}
		pve, err = proxmox.New(proxmox.Config{
			URL:         cfg.ProxmoxURL,
			TokenID:     cfg.ProxmoxTokenID,
			TokenSecret: cfg.ProxmoxTokenSecret,
			RootCAs:     roots,
		})
		if err != nil {
			return nil, nil, err
		}
	case cfg.ProxmoxTokenID != "" || cfg.ProxmoxTokenSecret != "":
		// A lost PROXMOX_URL must not move VM data to another source unnoticed.
		return nil, nil, errors.New("a Proxmox token is set without PROXMOX_URL")
	}

	var prom *prometheus.Client
	if cfg.PrometheusURL != "" {
		roots, err := prometheusCAs(cfg.PrometheusCAFile)
		if err != nil {
			return nil, nil, err
		}
		prom, err = prometheus.New(prometheus.Config{
			URL:       cfg.PrometheusURL,
			OrgID:     cfg.PrometheusOrgID,
			TokenFile: cfg.PrometheusTokenFile,
			RootCAs:   roots,
		})
		if err != nil {
			return nil, nil, err
		}
	}
	return pve, prom, nil
}

var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// guestConfig checks the settings of the guest data, whose label names become
// part of queries.
func guestConfig(cfg Config) (handler.GuestConfig, error) {
	out := handler.GuestConfig{
		ClusterLabel:          cfg.PrometheusClusterLabel,
		NodeExporterNodeLabel: cfg.PrometheusNodeExporterLabel,
		KubeStateNodeLabel:    cfg.PrometheusKubeStateLabel,
		ClusterValues:         map[string]string{},
	}
	for name, label := range map[string]string{
		"PROMETHEUS_CLUSTER_LABEL":                 out.ClusterLabel,
		"PROMETHEUS_NODE_EXPORTER_NODE_LABEL":      out.NodeExporterNodeLabel,
		"PROMETHEUS_KUBE_STATE_METRICS_NODE_LABEL": out.KubeStateNodeLabel,
	} {
		if !labelName.MatchString(label) || label == "__name__" {
			return out, fmt.Errorf("%s: %q is not a label name", name, label)
		}
	}
	// Two Clusters with one value would show each other's guest data.
	taken := map[string]string{}
	for _, entry := range splitList(cfg.PrometheusClusterValues) {
		cluster, value, _ := strings.Cut(entry, "=")
		namespace, name, _ := strings.Cut(cluster, "/")
		if namespace == "" || name == "" || value == "" {
			return out, fmt.Errorf("PROMETHEUS_CLUSTER_VALUES: %q is not namespace/name=value", entry)
		}
		if _, twice := out.ClusterValues[cluster]; twice {
			return out, fmt.Errorf("PROMETHEUS_CLUSTER_VALUES: %s is listed twice", cluster)
		}
		if other, ok := taken[value]; ok {
			return out, fmt.Errorf("PROMETHEUS_CLUSTER_VALUES: %s and %s have the same value %q", other, cluster, value)
		}
		taken[value] = cluster
		out.ClusterValues[cluster] = value
	}
	return out, nil
}

// prometheusCAs returns the pool of PROMETHEUS_CA_FILE, or nil for the system
// roots.
func prometheusCAs(file string) (*x509.CertPool, error) {
	if file == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(file) //nolint:gosec // The path is the operator's own PROMETHEUS_CA_FILE setting.
	if err != nil {
		return nil, fmt.Errorf("read prometheus ca: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("prometheus ca file holds no PEM certificate")
	}
	return roots, nil
}

// rootCAs returns the pool Proxmox certificates are verified against, or nil
// for the system roots when neither a file nor inline PEM is configured.
func rootCAs(file, inline string) (*x509.CertPool, error) {
	if file == "" && inline == "" {
		return nil, nil
	}

	roots := x509.NewCertPool()

	if file != "" {
		pem, err := os.ReadFile(file) //nolint:gosec // The path is the operator's own PROXMOX_CA_FILE setting.
		if err != nil {
			return nil, fmt.Errorf("read proxmox ca: %w", err)
		}

		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("proxmox ca file holds no PEM certificate")
		}
	}

	if inline != "" && !roots.AppendCertsFromPEM([]byte(inline)) {
		return nil, errors.New("PROXMOX_CA_PEM holds no PEM certificate")
	}

	return roots, nil
}

// shutdownTimeout lets running requests finish. It stays below the 30 seconds
// Kubernetes waits by default before it kills a pod.
const shutdownTimeout = 25 * time.Second

func main() {
	if err := run(); err != nil {
		slog.Error("proxmox backend failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var cfg Config
	if err := envconfig.Process("", &cfg); err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	setupLogging(cfg.LogLevel)

	pve, prom, err := sources(cfg)
	if err != nil {
		return err
	}

	kubeConfig, err := rest.InClusterConfig()
	if err != nil {
		return fmt.Errorf("in-cluster config: %w", err)
	}
	// Each API call gets its own limit, inside the handler's request deadline.
	kubeConfig.Timeout = 10 * time.Second
	dyn, err := dynamic.NewForConfig(kubeConfig)
	if err != nil {
		return fmt.Errorf("dynamic client: %w", err)
	}

	appNamespaces := splitList(cfg.ApplicationNamespaces)
	if len(appNamespaces) == 0 {
		ns := cfg.ArgocdNamespace
		if ns == "" {
			ns = currentNamespace()
		}
		appNamespaces = []string{ns}
	}
	opts := []handler.Option{
		handler.WithCluster(cfg.ClusterName, cfg.ClusterServer),
		handler.WithApplicationNamespaces(appNamespaces...),
	}
	if cfg.NamespacePattern != "" {
		re, err := regexp.Compile(cfg.NamespacePattern)
		if err != nil {
			return fmt.Errorf("NAMESPACE_PATTERN: %w", err)
		}
		opts = append(opts, handler.WithNamespacePattern(re))
	}
	selector, err := prometheus.ParseSelector(cfg.PrometheusPVESelector)
	if err != nil {
		return fmt.Errorf("PROMETHEUS_PVE_SELECTOR: %w", err)
	}
	guests, err := guestConfig(cfg)
	if err != nil {
		return err
	}
	if cfg.CacheTTL < 0 {
		return errors.New("CACHE_TTL must not be negative")
	}
	reads := cache.New(cfg.CacheTTL, handler.RequestTimeout, cacheSize)
	auth := handler.NewAuthorizer(dyn, opts...)
	var h *handler.Handler
	if pve != nil {
		h = handler.New(dyn, pve, auth)
		h.UseCache(reads)
	} else {
		h = handler.NewFromPrometheus(dyn, handler.Cached(prom, reads), selector, auth)
	}
	if prom != nil {
		h.UseGuests(handler.Cached(prom, reads), guests)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/machine", handler.Timed(h.Machine))
	mux.HandleFunc("GET /api/v1/machine/history", handler.Timed(h.History))
	mux.HandleFunc("GET /api/v1/cluster", handler.Timed(h.Cluster))
	mux.HandleFunc("GET /api/v1/cluster/history", handler.Timed(h.ClusterHistory))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      60 * time.Second,
		MaxHeaderBytes:    64 << 10, // the query is logged
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	errc := make(chan error, 1)
	go func() {
		slog.Info("starting proxmox backend", "port", cfg.Port, "proxmox", cfg.ProxmoxURL, "prometheus", prom.URL())
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
		close(errc)
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	return server.Shutdown(shutdownCtx)
}

// currentNamespace reads the namespace this pod runs in.
func currentNamespace() string {
	if b, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace"); err == nil {
		if ns := strings.TrimSpace(string(b)); ns != "" {
			return ns
		}
	}
	return "argocd"
}

func setupLogging(level string) {
	l := slog.LevelInfo
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: l})))
}

// splitList reads a comma-separated list and leaves out empty entries.
func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
