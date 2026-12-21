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

const GROUP = 'infrastructure.cluster.x-k8s.io';
const KIND = 'ProxmoxMachine';

// The names of the ProxmoxMachines of one namespace that Argo CD can open: it
// looks the selected node up in the resource tree and shows nothing for others.
export function linkableMachines(tree: Tree | undefined, namespace: string): Set<string> {
  const nodes = [...(tree?.nodes || []), ...(tree?.orphanedNodes || [])];
  return new Set(
    nodes.filter((n) => n.group === GROUP && n.kind === KIND && n.namespace === namespace).map((n) => n.name),
  );
}

// The current page with another resource selected. Everything else in the query
// stays, including `tab`: ArgoPlane is normally the same tab on both kinds.
export function machineUrl(location: { pathname: string; search: string }, namespace: string, name: string): string {
  const q = new URLSearchParams(location.search);
  // group/kind/namespace/name/container index
  q.set('node', `${GROUP}/${KIND}/${namespace}/${name}/0`);
  return `${location.pathname}?${q}`;
}

// Argo CD's router follows popstate, so this opens the panel without a reload.
export function navigate(url: string): void {
  window.history.pushState(null, '', url);
  window.dispatchEvent(new PopStateEvent('popstate'));
}
