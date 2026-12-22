import * as React from 'react';
import {
  SectionHeader,
  StatusBadge,
  EmptyState,
  Loading,
  DataTable,
  Cell,
  panel,
  spacing,
  colors,
  fontSize,
  useVisibleInterval,
} from '@argoplane/shared';
import { fetchCluster } from '../api';
import { ClusterView, ExtensionProps } from '../types';
import { bytes, diskTotal, percent, stateLabel, uptime, vmStatus } from './format';
import { CLUSTER, MACHINE, isPrevious, linkable } from '../nodeLink';
import { NodeLink } from './NodeLink';
import { Note } from './Note';

const REFRESH_INTERVAL = 30_000;

export const ClusterPanel: React.FC<ExtensionProps> = ({ resource, tree, application }) => {
  const [data, setData] = React.useState<ClusterView | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);

  const namespace = resource?.metadata?.namespace || '';
  const name = resource?.metadata?.name || '';
  const appName = application?.metadata?.name || '';
  const appNamespace = application?.metadata?.namespace || 'argocd';
  const project = application?.spec?.project || 'default';

  const previous = isPrevious(resource, CLUSTER);

  const load = React.useCallback((signal?: AbortSignal) => {
    if (previous) return;
    if (!namespace || !name) {
      setLoading(false);
      return;
    }
    fetchCluster(namespace, name, appNamespace, appName, project, signal)
      .then((v) => {
        if (signal?.aborted) return;
        setData(v);
        setError(null);
      })
      .catch((e) => { if (!signal?.aborted) setError(e.message); })
      .finally(() => { if (!signal?.aborted) setLoading(false); });
  }, [previous, namespace, name, appNamespace, appName, project]);

  React.useEffect(() => {
    const c = new AbortController();
    setLoading(true);
    load(c.signal);
    return () => c.abort();
  }, [load]);

  useVisibleInterval(load, REFRESH_INTERVAL);

  if (previous || (loading && !data)) return <Loading />;
  const machines = data?.machines || [];
  const openable = linkable(tree, MACHINE, namespace);
  return (
    <div style={panel}>
      {error && <Note error>{error}</Note>}
      <SectionHeader title="PROXMOX VMS" />
      {machines.length === 0 ? (
        <EmptyState message="No ProxmoxMachines carry this cluster's name" />
      ) : (
        <DataTable columns={['Machine', 'VM ID', 'State', 'Host', 'vCPU', 'CPU used', 'Memory', 'Disks', 'Uptime']}>
          {machines.map((m) => (
            <tr key={m.name} title={m.error || ''}>
              <Cell>{openable.has(m.name) ? <NodeLink kind={MACHINE} namespace={m.namespace} name={m.name} /> : m.name}</Cell>
              <Cell>{m.vmid ?? '-'}</Cell>
              <Cell><StatusBadge status={vmStatus(m)} label={stateLabel(m)} /></Cell>
              <Cell>{m.node || m.expectedNode || '-'}</Cell>
              <Cell>{m.error ? '-' : m.cpus ?? '-'}</Cell>
              <Cell>{m.error ? '-' : percent(m.cpuUsage)}</Cell>
              <Cell>{m.error ? '-' : `${bytes(m.memoryUsedBytes)} / ${bytes(m.memoryBytes)}`}</Cell>
              <Cell>{m.error ? '-' : bytes(diskTotal(m))}</Cell>
              <Cell isLast>{m.error ? m.error : uptime(m.uptimeSeconds)}</Cell>
            </tr>
          ))}
        </DataTable>
      )}
      {data?.truncated && (
        <div style={{ marginTop: spacing[2], color: colors.gray400, fontSize: fontSize.xs }}>
          Only the first 50 machines are shown.
        </div>
      )}
    </div>
  );
};
