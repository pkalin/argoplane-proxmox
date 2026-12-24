import * as React from 'react';
import { EmptyState, Loading, SectionHeader, colors, fontSize, fonts, spacing } from '@argoplane/shared';
import { fetchHistory } from '../api';
import { RANGES, Stats } from '../history';
import { sourceName } from '../overview';
import { AppScope, HistoryPoint, HistoryRange, HistoryView } from '../types';
import { useHistory } from '../useHistory';
import { bytes } from './format';
import { LineChart } from './LineChart';
import { Note } from './Note';

// Proxmox adds one value a minute at most.
const REFRESH_INTERVAL = 60_000;

export const MEMORY_TITLE = 'Memory, with file cache';

export const MemoryHint: React.FC = () => (
  <div style={{ marginTop: spacing[2], fontSize: fontSize.xs, fontFamily: fonts.mono, color: colors.gray500 }}>
    Proxmox counts the file cache inside the VM as used memory, so a high value is normal for Linux.
  </div>
);

const size = (v: number) => (v < 1 ? '0' : bytes(v));
const rate = (v: number) => (v < 1 ? '0' : `${bytes(v)}/s`);
const fraction = (percent: number | null) => (percent === null ? null : percent / 100);
const waited = (s?: Stats) => s && { avg: s.avg / 100, max: s.max / 100 };
export const share = (v: number) => `${Number((v * 100).toFixed(1))}%`;

export const HistoryCharts: React.FC<{ view: HistoryView }> = ({ view: { points, range, source, stats = {} } }) => {
  const [hover, setHover] = React.useState<number | null>(null);
  if (Object.keys(stats).length === 0) return <EmptyState message={`${sourceName(source)} has no history for this machine yet`} />;
  const line = (key: Exclude<keyof HistoryPoint, 'time'>) => points.map((p) => p[key]);
  const shared = { times: points.map((p) => p.time), range, hover, onHover: setHover };
  const memory = Math.max(1024, ...points.map((p) => p.maxMem ?? 0));
  return (
    <>
      <div style={chartGrid}>
        <LineChart {...shared} title="CPU" format={share} floor={0.1}
          series={[
            { label: 'peak', color: colors.blueText, values: line('cpuPeak'), aid: true },
            { label: 'used', color: colors.orange500, values: line('cpu'), stats: stats.cpu },
          ]} />
        <LineChart {...shared} title={MEMORY_TITLE} format={size} floor={memory} binary
          series={[
            { label: 'assigned', color: colors.gray400, values: line('maxMem'), aid: true, dashed: true },
            // Only the Proxmox API has it.
            ...(source === 'prometheus' ? [] : [{ label: 'on host', color: colors.blueText, values: line('memHost'), stats: stats.memHost }]),
            { label: 'used', color: colors.orange500, values: line('mem'), stats: stats.mem },
          ]} />
        <LineChart {...shared} title="Network" format={rate} floor={1024} binary
          series={[
            { label: 'in', color: colors.blueText, values: line('netIn'), stats: stats.netIn },
            { label: 'out', color: colors.orange500, values: line('netOut'), stats: stats.netOut },
          ]} />
        <LineChart {...shared} title="Disk" format={rate} floor={1024} binary
          series={[
            { label: 'read', color: colors.blueText, values: line('diskRead'), stats: stats.diskRead },
            { label: 'write', color: colors.orange500, values: line('diskWrite'), stats: stats.diskWrite },
          ]} />
        {points.some((p) => p.waitCPU !== null || p.waitMem !== null || p.waitDisk !== null) && (
          <LineChart {...shared} title="Time waiting for the host" format={share} floor={0.05} wide
            series={[
              { label: 'CPU', color: colors.orange500, values: line('waitCPU').map(fraction), stats: waited(stats.waitCPU) },
              { label: 'memory', color: colors.greenText, values: line('waitMem').map(fraction), stats: waited(stats.waitMem) },
              { label: 'disk', color: colors.blueText, values: line('waitDisk').map(fraction), stats: waited(stats.waitDisk) },
            ]} />
        )}
      </div>
      <MemoryHint />
    </>
  );
};

export const RangePicker: React.FC<{ range: HistoryRange; onChange: (r: HistoryRange) => void }> = ({ range, onChange }) => (
  <span style={{ display: 'inline-flex', gap: spacing[1] }}>
    {RANGES.map((r) => (
      <button key={r.value} type="button" aria-pressed={r.value === range} onClick={() => onChange(r.value)}
        style={r.value === range ? { ...choice, color: colors.orange600, fontWeight: 600 } : choice}>
        {r.label}
      </button>
    ))}
  </span>
);

const choice: React.CSSProperties = {
  background: 'none', border: 'none', padding: spacing[1], cursor: 'pointer',
  fontSize: fontSize.sm, fontFamily: fonts.mono, color: colors.gray500,
};

// Two columns at most.
export const chartGrid: React.CSSProperties = {
  display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(max(340px, 40%), 1fr))', gap: spacing[3],
};

export const History: React.FC<AppScope> = ({ namespace, name, appNamespace, appName, project }) => {
  const fetcher = React.useCallback(
    (range: HistoryRange, signal?: AbortSignal) => fetchHistory(namespace, name, range, appNamespace, appName, project, signal),
    [namespace, name, appNamespace, appName, project],
  );
  const { range, setRange, data, error } = useHistory(fetcher, REFRESH_INTERVAL);
  return (
    <div style={{ margin: `${spacing[5]}px 0` }}>
      <SectionHeader title="HISTORY" action={<RangePicker range={range} onChange={setRange} />} />
      {(error || data?.error) && <Note error>{error || data?.error}</Note>}
      {data && !data.error && <HistoryCharts view={data} />}
      {!data && !error && <Loading />}
    </div>
  );
};
