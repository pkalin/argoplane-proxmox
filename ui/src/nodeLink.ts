export interface TreeNode {
  group?: string;
  kind: string;
  namespace?: string;
  name: string;
}

export interface Tree {
  nodes?: TreeNode[];
  orphanedNodes?: TreeNode[];
}

export interface Kind {
  group: string;
  kind: string;
}

export const MACHINE: Kind = { group: 'infrastructure.cluster.x-k8s.io', kind: 'ProxmoxMachine' };
export const CLUSTER: Kind = { group: 'cluster.x-k8s.io', kind: 'Cluster' };

const CLUSTER_NAME_LABEL = 'cluster.x-k8s.io/cluster-name';

// The names of the resources of one kind and namespace that Argo CD can open: it
// looks the selected node up in the resource tree and shows nothing for others.
export function linkable(tree: Tree | undefined, { group, kind }: Kind, namespace: string): Set<string> {
  const nodes = [...(tree?.nodes || []), ...(tree?.orphanedNodes || [])];
  return new Set(
    nodes.filter((n) => n.group === group && n.kind === kind && n.namespace === namespace).map((n) => n.name),
  );
}

// The Cluster a ProxmoxMachine belongs to, if Argo CD can open it.
export function clusterOf(resource: any, tree: Tree | undefined): string | undefined {
  const name = resource?.metadata?.labels?.[CLUSTER_NAME_LABEL];
  return name && linkable(tree, CLUSTER, resource.metadata.namespace || '').has(name) ? name : undefined;
}

// Right after a link is followed, Argo CD renders the tab of the new resource
// with the previous one still in `resource`.
export function isPrevious(resource: any, { kind }: Kind): boolean {
  return !!resource?.kind && resource.kind !== kind;
}

// The current page with another resource selected. Everything else in the query
// stays, including `tab`: ArgoPlane is normally the same tab on both kinds.
export function nodeUrl(
  location: { pathname: string; search: string }, { group, kind }: Kind, namespace: string, name: string,
): string {
  const q = new URLSearchParams(location.search);
  // group/kind/namespace/name/container index
  q.set('node', `${group}/${kind}/${namespace}/${name}/0`);
  return `${location.pathname}?${q}`;
}

// Argo CD's router follows popstate, so this opens the panel without a reload.
export function navigate(url: string): void {
  window.history.pushState(null, '', url);
  window.dispatchEvent(new PopStateEvent('popstate'));
}

// Identifies what a panel shows: the resource and the Application around it. The
// UID tells a resource from an earlier one with the same name.
export function scopeKey({ resource, application }: { resource?: any; application?: any }): string {
  const id = (o: any) => [o?.kind, o?.metadata?.namespace, o?.metadata?.name, o?.metadata?.uid].join('/');
  return `${id(resource)} ${id(application)}`;
}
