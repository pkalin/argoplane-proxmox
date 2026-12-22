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

	"github.com/pkalin/argoplane-proxmox/backend/internal/handler"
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

	ProxmoxURL         string `envconfig:"PROXMOX_URL" required:"true"`
	ProxmoxTokenID     string `envconfig:"PROXMOX_TOKEN_ID" required:"true"`
	ProxmoxTokenSecret string `envconfig:"PROXMOX_TOKEN_SECRET" required:"true"`
	// PEM file with the CA that signed the Proxmox API certificate. Empty
	// means the system roots.
	ProxmoxCAFile string `envconfig:"PROXMOX_CA_FILE"`
	// The same CA as PEM text, for deployments that cannot mount a file. It
	// is added to PROXMOX_CA_FILE when both are set.
	ProxmoxCAPEM string `envconfig:"PROXMOX_CA_PEM"`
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

	roots, err := rootCAs(cfg.ProxmoxCAFile, cfg.ProxmoxCAPEM)
	if err != nil {
		return err
	}

	pve, err := proxmox.New(proxmox.Config{
		URL:         cfg.ProxmoxURL,
		TokenID:     cfg.ProxmoxTokenID,
		TokenSecret: cfg.ProxmoxTokenSecret,
		RootCAs:     roots,
	})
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
	h := handler.New(dyn, pve, handler.NewAuthorizer(dyn, opts...))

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
		slog.Info("starting proxmox backend", "port", cfg.Port, "proxmox", cfg.ProxmoxURL)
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
