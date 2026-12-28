import * as React from 'react';
import {
  SectionHeader,
  MetaRow,
  MetricCard,
  StatusBadge,
  EmptyState,
  Loading,
  DataTable,
  Cell,
  Tag,
  ProgressBar,
  panel,
  spacing,
  colors,
  fonts,
  fontSize,
} from '@argoplane/shared';
import { fetchMachine } from '../api';
import { ExtensionProps, GuestView, MachineView } from '../types';
import { diskTotal, guestText, movedFrom, shareOf, sourceName, vmStatus } from '../overview';
import { bytes, percent, stateLabel, uptime } from './format';
import { CLUSTER, MACHINE, clusterOf, isPrevious, scopeKey } from '../nodeLink';
import { History } from './History';
import { usePolling } from '../usePolling';
import { NodeLink } from './NodeLink';
import { Note } from './Note';
import { SourceHint } from './SourceHint';

const REFRESH_INTERVAL = 30_000;

// What the node inside the VM reports, next to what the VM was given.
const Guest: React.FC<{ g: GuestView; cpus?: number; memoryBytes?: number }> = ({ g, cpus, memoryBytes }) => {
  const text = guestText(g, bytes);
  const of = (part?: number, whole?: number) => {
    const share = shareOf(part, whole);
    return share === undefined ? undefined : `${percent(share)} of assigned`;
  };
  return (
    <div style={{ marginTop: spacing[5] }}>
      <SectionHeader title="INSIDE THE VM, FROM PROMETHEUS" />
      {g.error && <Note error>{g.error}</Note>}
      <div style={{ display: 'flex', gap: spacing[3], margin: `${spacing[3]}px 0`, flexWrap: 'wrap' }}>
        <MetricCard label="Memory in use, without file cache" value={text.used} unit={of(g.memoryUsedBytes, memoryBytes)} />
        <MetricCard label="Memory requested by pods"
          value={text.requestedMemory}
          unit={of(g.memoryRequestedBytes, memoryBytes)} />
        <MetricCard label="CPU requested by pods" value={text.requestedCpu} unit={of(g.cpuRequested, cpus)} />
      </div>
    </div>
  );
};

export const MachineDetails: React.FC<{ m: MachineView; children?: React.ReactNode }> = ({ m, children }) => {
  const memPct = m.memoryBytes ? (m.memoryUsedBytes || 0) / m.memoryBytes : undefined;
  const fromSeries = m.source === 'prometheus';
  return (
    <div>
      {m.error && <Note>{m.error}</Note>}
      {movedFrom(m) && (
        <Note>
          The ProxmoxMachine records node {m.expectedNode}; {sourceName(m.source)} shows the VM on {m.node}.
        </Note>
      )}
      <SectionHeader title="VIRTUAL MACHINE" />
      {fromSeries && (
        <SourceHint>
          From Prometheus (prometheus-pve-exporter), which has no disk list, pool, CPU layout or memory on the host. A
          paused VM shows as running.
        </SourceHint>
      )}
      <MetaRow items={[
        { label: 'State', value: <StatusBadge status={vmStatus(m)} label={stateLabel(m)} /> },
        { label: 'VM ID', value: m.vmid ?? '-' },
        { label: 'Host', value: m.node || m.expectedNode || '-' },
        { label: 'Name', value: m.vmName || '-' },
        { label: 'Role', value: m.controlPlane ? 'control plane' : m.group || 'worker' },
        { label: 'IP', value: m.addresses?.join(', ') || '-' },
        fromSeries ? { label: 'HA', value: m.haState || '-' } : { label: 'Pool', value: m.pool || '-' },
        { label: 'Uptime', value: uptime(m.uptimeSeconds) },
      ]} />
      {m.tags && m.tags.length > 0 && (
        <div style={{ display: 'flex', gap: spacing[1], margin: `${spacing[2]}px 0` }}>
          {m.tags.map((t) => <Tag key={t}>{t}</Tag>)}
        </div>
      )}
      {!m.error && (
        <>
          <div style={{ display: 'flex', gap: spacing[3], margin: `${spacing[3]}px 0`, flexWrap: 'wrap' }}>
            <MetricCard label="vCPU" value={String(m.cpus ?? '-')}
              unit={m.sockets && m.cores ? `${m.sockets}x${m.cores}${m.cpuType ? ' ' + m.cpuType : ''}` : undefined} />
            <MetricCard label="CPU used" value={percent(m.cpuUsage)} />
            <MetricCard label="Memory" value={bytes(m.memoryBytes)} />
            <MetricCard label="Memory used" value={bytes(m.memoryUsedBytes)} unit={percent(memPct)} />
            {fromSeries
              ? <MetricCard label="Root disk" value={bytes(diskTotal(m))} />
              : <MetricCard label="Disks" value={bytes(diskTotal(m))} unit={`${(m.disks || []).length} disk(s)`} />}
          </div>
          {memPct !== undefined && <ProgressBar percent={Math.min(100, memPct * 100)} />}
          {m.guest && <Guest g={m.guest} cpus={m.cpus} memoryBytes={m.memoryBytes} />}
          {children}
          {!fromSeries && (
            <>
              <SectionHeader title="DISKS" />
              {(m.disks || []).length === 0 ? (
                <EmptyState message="No disks in the VM config" />
              ) : (
                <DataTable columns={['Slot', 'Storage', 'Volume', 'Size']}>
                  {(m.disks || []).map((d) => (
                    <tr key={d.slot}>
                      <Cell>{d.slot}</Cell>
                      <Cell>{d.storage || '-'}</Cell>
                      <Cell>{d.volume}</Cell>
                      <Cell>{bytes(d.sizeBytes)}</Cell>
                    </tr>
                  ))}
                </DataTable>
              )}
            </>
          )}
        </>
      )}
      {m.providerID && (
        <div style={{ marginTop: spacing[3], color: colors.gray400, fontFamily: fonts.mono, fontSize: fontSize.xs }}>
          {m.providerID}
        </div>
      )}
    </div>
  );
};

// Another resource or Application starts afresh, so that it never shows the data
// of the one before.
export const MachinePanel: React.FC<ExtensionProps> = (props) => <Panel key={scopeKey(props)} {...props} />;

const Panel: React.FC<ExtensionProps> = ({ resource, tree, application }) => {
  const [data, setData] = React.useState<MachineView | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState<string | null>(null);

  const namespace = resource?.metadata?.namespace || '';
  const name = resource?.metadata?.name || '';
  const appName = application?.metadata?.name || '';
  const appNamespace = application?.metadata?.namespace || 'argocd';
  const project = application?.spec?.project || 'default';

  const previous = isPrevious(resource, MACHINE);

  const load = React.useCallback(async (signal: AbortSignal) => {
    if (previous) return;
    if (!namespace || !name) {
      setLoading(false);
      return;
    }
    await fetchMachine(namespace, name, appNamespace, appName, project, signal)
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
  const cluster = clusterOf(resource, tree);
  return (
    <div style={panel}>
      {cluster && (
        <div style={{ marginBottom: spacing[3], fontSize: fontSize.sm }}>
          <NodeLink kind={CLUSTER} namespace={namespace} name={cluster}>&larr; Cluster {cluster}</NodeLink>
        </div>
      )}
      {error && <Note error>{error}</Note>}
      {data ? (
        <MachineDetails m={data}>
          <History key={data.providerID} namespace={namespace} name={name}
            appNamespace={appNamespace} appName={appName} project={project} />
        </MachineDetails>
      ) : !error && <EmptyState message="No data" />}
    </div>
  );
};
