package handler

// The Application lookup, cache and namespace check follow the events
// backend of ArgoPlane (extensions/events/backend/internal/handler/authz.go).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

var applicationGVR = schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}

var (
	validNamespace = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// DNS-1123 subdomain, which covers every Kubernetes object name.
	validName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
)

// auditLog records every data access with the identity Argo CD forwarded.
func auditLog(r *http.Request, action, namespace, name string, extra ...any) {
	args := []any{
		"action", action,
		"namespace", namespace,
		"name", name,
		"user", r.Header.Get("Argocd-Username"),
		"user_groups", r.Header.Get("Argocd-User-Groups"),
		"app", r.Header.Get("Argocd-Application-Name"),
		"project", r.Header.Get("Argocd-Project-Name"),
		"remote_addr", r.RemoteAddr,
	}
	slog.Info("security.audit", append(args, extra...)...)
}

// Authorizer decides whether the Application a request came from manages a
// namespace on the cluster this backend serves.
type Authorizer struct {
	client dynamic.Interface
	cache  appCache
	// appNamespaces lists the namespaces Applications may live in. Empty
	// means any; the RBAC Role still limits what can be read.
	appNamespaces map[string]struct{}
	// namespacePattern, when set, must match every requested namespace, on
	// top of the Application check.
	namespacePattern *regexp.Regexp
	clusterName      string
	clusterServer    string
}

// Option configures an Authorizer.
type Option func(*Authorizer)

// WithCluster rejects Applications whose destination is another cluster.
// Proxmox machines are CAPI objects on the management cluster, so this is the
// cluster the backend runs on.
func WithCluster(name, server string) Option {
	return func(a *Authorizer) {
		a.clusterName = name
		a.clusterServer = strings.TrimSuffix(server, "/")
	}
}

// WithApplicationNamespaces limits the namespaces Applications are read from.
func WithApplicationNamespaces(ns ...string) Option {
	return func(a *Authorizer) {
		for _, n := range ns {
			if n = strings.TrimSpace(n); n != "" {
				if a.appNamespaces == nil {
					a.appNamespaces = map[string]struct{}{}
				}
				a.appNamespaces[n] = struct{}{}
			}
		}
	}
}

// WithNamespacePattern adds a pattern every requested namespace must match.
func WithNamespacePattern(re *regexp.Regexp) Option {
	return func(a *Authorizer) { a.namespacePattern = re }
}

// NewAuthorizer builds an Authorizer on a dynamic client.
func NewAuthorizer(client dynamic.Interface, opts ...Option) *Authorizer {
	a := &Authorizer{client: client}
	for _, o := range opts {
		o(a)
	}
	return a
}

var errOtherCluster = errors.New("application targets a different cluster")

// Authorize writes an error and returns false unless the request names a
// valid object in a namespace the calling Application manages.
func (a *Authorizer) Authorize(w http.ResponseWriter, r *http.Request, namespace, name string) bool {
	if namespace == "" || len(namespace) > 63 || !validNamespace.MatchString(namespace) {
		WriteError(w, http.StatusBadRequest, "invalid namespace")
		return false
	}
	if name == "" || len(name) > 253 || !validName.MatchString(name) {
		WriteError(w, http.StatusBadRequest, "invalid name")
		return false
	}
	if a.namespacePattern != nil && !a.namespacePattern.MatchString(namespace) {
		WriteError(w, http.StatusForbidden, "namespace not served by this backend")
		return false
	}
	appNs, appName, ok := appFromHeader(r)
	if !ok {
		WriteError(w, http.StatusForbidden, "request must come through ArgoCD proxy")
		return false
	}
	if a.appNamespaces != nil {
		if _, ok := a.appNamespaces[appNs]; !ok {
			WriteError(w, http.StatusForbidden, "application namespace not served by this backend")
			return false
		}
	}
	allowed, err := a.allowedNamespaces(r.Context(), appNs, appName)
	if err != nil {
		if errors.Is(err, errOtherCluster) {
			WriteError(w, http.StatusForbidden, "application deploys to a cluster this backend does not serve")
			return false
		}
		slog.Warn("security.rejected", "reason", "failed to resolve allowed namespaces", "error", err, "app", appName, "app_namespace", appNs)
		WriteError(w, http.StatusForbidden, "unable to authorize namespace")
		return false
	}
	if _, ok := allowed[namespace]; !ok {
		WriteError(w, http.StatusForbidden, "namespace not managed by this application")
		return false
	}
	return true
}

func appFromHeader(r *http.Request) (namespace, name string, ok bool) {
	parts := strings.SplitN(r.Header.Get("Argocd-Application-Name"), ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	if !validNamespace.MatchString(parts[0]) || !validName.MatchString(parts[1]) {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func (a *Authorizer) application(ctx context.Context, appNs, appName string) (*unstructured.Unstructured, error) {
	key := appNs + "/" + appName
	if app, ok := a.cache.get(key, time.Now()); ok {
		return app, nil
	}
	app, err := a.client.Resource(applicationGVR).Namespace(appNs).Get(ctx, appName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get application %s/%s: %w", appNs, appName, err)
	}
	a.cache.put(key, app, time.Now())
	return app, nil
}

// allowedNamespaces is the Application's destination namespace plus every
// namespace in which it has a synced resource, except Argo CD's own Application
// CRs. A resource that is not synced may exist only in Git.
func (a *Authorizer) allowedNamespaces(ctx context.Context, appNs, appName string) (map[string]struct{}, error) {
	app, err := a.application(ctx, appNs, appName)
	if err != nil {
		return nil, err
	}
	if !a.servesCluster(app) {
		return nil, errOtherCluster
	}
	allowed := map[string]struct{}{}
	if dest, _, _ := unstructured.NestedString(app.Object, "spec", "destination", "namespace"); dest != "" {
		allowed[dest] = struct{}{}
	}
	resources, _, _ := unstructured.NestedSlice(app.Object, "status", "resources")
	for _, res := range resources {
		m, ok := res.(map[string]any)
		if !ok {
			continue
		}
		if g, _ := m["group"].(string); g == "argoproj.io" {
			continue
		}
		if status, _ := m["status"].(string); status != "Synced" {
			continue
		}
		if ns, _ := m["namespace"].(string); ns != "" {
			allowed[ns] = struct{}{}
		}
	}
	return allowed, nil
}

func (a *Authorizer) servesCluster(app *unstructured.Unstructured) bool {
	if a.clusterName == "" && a.clusterServer == "" {
		return true
	}
	name, _, _ := unstructured.NestedString(app.Object, "spec", "destination", "name")
	server, _, _ := unstructured.NestedString(app.Object, "spec", "destination", "server")
	return (a.clusterName != "" && name == a.clusterName) ||
		(a.clusterServer != "" && strings.TrimSuffix(server, "/") == a.clusterServer)
}

const appCacheTTL = 10 * time.Second

type cachedApp struct {
	app     *unstructured.Unstructured
	expires time.Time
}

// appCache keeps Applications for appCacheTTL; failed lookups are not cached.
type appCache struct {
	mu    sync.Mutex
	items map[string]cachedApp
}

func (c *appCache) get(key string, now time.Time) (*unstructured.Unstructured, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok || now.After(e.expires) {
		return nil, false
	}
	return e.app, true
}

func (c *appCache) put(key string, app *unstructured.Unstructured, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[string]cachedApp{}
	}
	for k, e := range c.items {
		if now.After(e.expires) {
			delete(c.items, k)
		}
	}
	c.items[key] = cachedApp{app: app, expires: now.Add(appCacheTTL)}
}
