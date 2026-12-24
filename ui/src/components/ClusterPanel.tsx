import * as React from 'react';
import {
  SectionHeader,
  MetaRow,
  StatusBadge,
  EmptyState,
  Loading,
  DataTable,
  Cell,
  panel,
  colors,
} from '@argoplane/shared';
import { fetchCluster } from '../api';
import { ClusterView, ExtensionProps } from '../types';
import { diskTotal, guestText, movedFrom, placement, memoryShare, shareOf, sortMachines, sourceName, summarize, vmStatus } from '../overview';
import { bytes, percent, stateLabel, uptime } from './format';
import { CLUSTER, MACHINE, isPrevious, linkable, scopeKey } from '../nodeLink';
import { ClusterHistory } from './ClusterHistory';
import { HostMap } from './HostMap';
import { Meter } from './Meter';
import { usePolling } from '../usePolling';
import { NodeLink } from './NodeLink';
import { Note } from './Note';
import { SourceHint } from './SourceHint';

const REFRESH_INTERVAL = 30_000;

// Another resource or Application starts afresh, so that it never shows the data
// of the one before.
export const ClusterPanel: React.FC<ExtensionProps> = (props) => <Panel key={scopeKey(props)} {...props} />;

const Panel: React.FC<ExtensionProps> = ({ resource, tree, application }) => {
  const [data, setData] = React.useState<ClusterView | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);
  // The machine the pointer is on, in the map, the table or a legend.
  const [focus, setFocus] = React.useState<string | null>(null);

  const namespace = resource?.metadata?.namespace || '';
  const name = resource?.metadata?.name || '';
  const appName = application?.metadata?.name || '';
  const appNamespace = application?.metadata?.namespace || 'argocd';
  const project = application?.spec?.project || 'default';

  const previous = isPrevious(resource, CLUSTER);

  const load = React.useCallback(async (signal: AbortSignal) => {
    if (previous) return;
    if (!namespace || !name) {
      setLoading(false);
      return;
    }
    await fetchCluster(namespace, name, appNamespace, appName, project, signal)
      .then((v) => {
        if (signal.aborted) return;
        setData(v);
        setError(null);
      })
      .catch((e) => { if (!signal.aborted) setError(e.message); })
      .finally(() => { if (!signal.aborted) setLoading(false); });
  }, [previous, namespace, name, appNamespace, appName, project]);

  usePolling(load, REFRESH_INTERVAL);

  if (previous || (loading && !data)) return <Loading />;
  const machines = sortMachines(data?.machines || []);
  const total = summarize(machines);
  const hosts = placement(machines);
  const openable = linkable(tree, MACHINE, namespace);
  const fromSeries = data?.source === 'prometheus';
  const guests = machines.some((m) => m.guest);
  const guestError = machines.find((m) => m.guest?.error)?.guest?.error;
  return (
    <div style={panel}>
      {error && <Note error>{error}</Note>}
      {hosts.filter((h) => h.breaksQuorum).map((h) => (
        <Note key={h.host}>
          {h.controlPlanes} control plane machines run on {h.host}. Losing that host loses the control plane majority.
        </Note>
      ))}
      {guestError && <Note error>Inside the VMs: {guestError}</Note>}
      {data?.truncated && <Note>This cluster has more than 50 machines. Only 50 are shown and counted, the control plane first.</Note>}
      <SectionHeader title="PROXMOX VMS" />
      {fromSeries && (
        <SourceHint>From {sourceName(data?.source)} (prometheus-pve-exporter). Of the disks only each root disk is known.</SourceHint>
      )}
      {machines.length > 0 && (
        <MetaRow items={[
          { label: 'Machines', value: total.problems ? `${total.total}, ${total.problems} with problems` : total.total },
          { label: 'vCPU', value: total.cpus },
          { label: 'Memory', value: `${bytes(total.memoryUsedBytes)} / ${bytes(total.memoryBytes)}` },
          { label: fromSeries ? 'Root disks' : 'Disks', value: bytes(total.diskBytes) },
        ]} />
      )}
      {machines.length > 0 && (
        <HostMap cluster={name} machines={machines} placement={hosts} openable={openable} focus={focus} onFocus={setFocus} />
      )}
      {data && machines.length === 0 && <EmptyState message="No ProxmoxMachines carry this cluster's name" />}
      {machines.length > 0 && (
        <DataTable columns={['Machine', 'Role', 'VM ID', 'State', 'Host', 'CPU used', 'Memory',
          ...(guests ? ['In use inside', 'Pod requests'] : []), fromSeries ? 'Root disk' : 'Disks', 'Uptime']}>
          {machines.map((m) => (
            <tr key={m.name} title={m.error || ''} onMouseEnter={() => setFocus(m.name)} onMouseLeave={() => setFocus(null)}
              style={{ background: focus === m.name ? colors.gray100 : undefined }}>
              <Cell>{openable.has(m.name) ? <NodeLink kind={MACHINE} namespace={m.namespace} name={m.name} /> : m.name}</Cell>
              <Cell>{m.controlPlane ? 'control plane' : m.group || 'worker'}</Cell>
              <Cell>{m.vmid ?? '-'}</Cell>
              <Cell><StatusBadge status={vmStatus(m)} label={stateLabel(m)} /></Cell>
              <Cell>
                {m.node || m.expectedNode || '-'}
                {movedFrom(m) && (
                  <span style={{ color: colors.gray500 }} title="The ProxmoxMachine still records the old host">
                    {' '}(from {movedFrom(m)})
                  </span>
                )}
              </Cell>
              <Cell>{m.error ? '-' : <Meter fraction={m.cpuUsage}>{percent(m.cpuUsage)} of {m.cpus ?? '-'}</Meter>}</Cell>
              <Cell>{m.error ? '-' : <Meter fraction={memoryShare(m)}>{bytes(m.memoryUsedBytes)} / {bytes(m.memoryBytes)}</Meter>}</Cell>
              {guests && (
                <>
                  <Cell>{m.guest
                    ? <Meter fraction={shareOf(m.guest.memoryUsedBytes, m.memoryBytes)}>{guestText(m.guest, bytes).used}</Meter>
                    : '-'}</Cell>
                  <Cell>{m.guest ? `${guestText(m.guest, bytes).requestedMemory}, ${guestText(m.guest, bytes).requestedCpu} CPU` : '-'}</Cell>
                </>
              )}
              <Cell>{m.error ? '-' : bytes(diskTotal(m))}</Cell>
              <Cell isLast>{m.error ? m.error : uptime(m.uptimeSeconds)}</Cell>
            </tr>
          ))}
        </DataTable>
      )}
      {machines.length > 0 && (
        <ClusterHistory namespace={namespace} name={name}
          appNamespace={appNamespace} appName={appName} project={project} focus={focus} onFocus={setFocus} />
      )}
    </div>
  );
};
