import { ClusterHistoryView, ClusterView, HistoryRange, HistoryView, MachineView } from './types';

function argoHeaders(appNamespace: string, appName: string, project: string) {
  return {
    'Argocd-Application-Name': `${appNamespace}:${appName}`,
    'Argocd-Project-Name': project,
  };
}

async function jsonFetch<T>(url: string, headers: Record<string, string>, signal?: AbortSignal): Promise<T> {
  const response = await fetch(url, { headers, signal });
  if (!response.ok) {
    let detail = response.statusText;
    try {
      const body = await response.json();
      if (body && typeof body.error === 'string') detail = body.error;
    } catch {
      // keep the status text
    }
    throw new Error(`HTTP ${response.status}: ${detail}`);
  }
  return response.json();
}

// The backend resolves the VM from the ProxmoxMachine in the API server; the
// browser only names the object.
export function fetchMachine(
  namespace: string, name: string,
  appNamespace: string, appName: string, project: string,
  signal?: AbortSignal,
): Promise<MachineView> {
  const q = new URLSearchParams({ namespace, name });
  return jsonFetch(`/extensions/proxmox/api/v1/machine?${q}`, argoHeaders(appNamespace, appName, project), signal);
}

export function fetchHistory(
  namespace: string, name: string, range: HistoryRange,
  appNamespace: string, appName: string, project: string,
  signal?: AbortSignal,
): Promise<HistoryView> {
  const q = new URLSearchParams({ namespace, name, range });
  return jsonFetch(`/extensions/proxmox/api/v1/machine/history?${q}`, argoHeaders(appNamespace, appName, project), signal);
}

export function fetchCluster(
  namespace: string, name: string,
  appNamespace: string, appName: string, project: string,
  signal?: AbortSignal,
): Promise<ClusterView> {
  const q = new URLSearchParams({ namespace, name });
  return jsonFetch(`/extensions/proxmox/api/v1/cluster?${q}`, argoHeaders(appNamespace, appName, project), signal);
}

export function fetchClusterHistory(
  namespace: string, name: string, range: HistoryRange,
  appNamespace: string, appName: string, project: string,
  signal?: AbortSignal,
): Promise<ClusterHistoryView> {
  const q = new URLSearchParams({ namespace, name, range });
  return jsonFetch(`/extensions/proxmox/api/v1/cluster/history?${q}`, argoHeaders(appNamespace, appName, project), signal);
}
