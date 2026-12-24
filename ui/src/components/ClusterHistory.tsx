import * as React from 'react';
import { EmptyState, Loading, SectionHeader, colors, fontSize, fonts, spacing } from '@argoplane/shared';
import { fetchClusterHistory } from '../api';
import { MachineLine, machineLines } from '../history';
import { shortName, sourceName } from '../overview';
import { AppScope, ClusterHistoryView, HistoryRange } from '../types';
import { useHistory } from '../useHistory';
import { MEMORY_TITLE, MemoryHint, RangePicker, chartGrid, share } from './History';
import { LineChart } from './LineChart';
import { Note } from './Note';

// With the Proxmox API it costs two calls per machine.
const REFRESH_INTERVAL = 5 * 60_000;

const PALETTE = [
  colors.orange500, colors.blueText, colors.greenText, colors.redText, colors.yellowText,
  colors.blueSolid, colors.gray600, colors.redSolid, colors.greenSolid, colors.orange300,
];

interface FocusProps {
  // Full name of the machine pointed at anywhere in the tab.
  focus: string | null;
  onFocus: (name: string | null) => void;
}

export const ClusterCharts: React.FC<FocusProps & { cluster: string; view: ClusterHistoryView }> = ({ cluster, view, focus, onFocus }) => {
  const [hover, setHover] = React.useState<number | null>(null);
  const lines = React.useMemo(
    () => ({ cpu: machineLines(view.machines, 'cpu'), mem: machineLines(view.machines, 'mem') }), [view],
  );
  if (lines.cpu.length + lines.mem.length === 0) return <EmptyState message={`${sourceName(view.source)} has no history for these machines yet`} />;
  // A machine has the same color in both charts.
  const names = [...new Set([...lines.cpu, ...lines.mem].flatMap((l) => l.name || []))].sort();
  const series = (ls: MachineLine[]) => ls.map((l) => (l.name
    ? { id: l.name, label: shortName(cluster, l.name), color: PALETTE[names.indexOf(l.name) % PALETTE.length], values: l.values, avg: l.avg }
    : { label: `average of ${l.others} others`, color: colors.gray400, values: l.values, avg: l.avg, dashed: true }));
  const shared = {
    times: view.times, range: view.range, hover, onHover: setHover, format: share, many: true,
    // The shared average has no machine to bring out elsewhere in the tab.
    focus, onFocus: (id: string | null) => onFocus(id !== null && names.includes(id) ? id : null),
  };
  return (
    <div style={chartGrid}>
      <LineChart {...shared} title="CPU used" floor={0.1} series={series(lines.cpu)} />
      <LineChart {...shared} title={MEMORY_TITLE} floor={1} series={series(lines.mem)} />
    </div>
  );
};

export const ClusterHistory: React.FC<AppScope & FocusProps> = ({ namespace, name, appNamespace, appName, project, focus, onFocus }) => {
  const fetcher = React.useCallback(
    (range: HistoryRange, signal?: AbortSignal) => fetchClusterHistory(namespace, name, range, appNamespace, appName, project, signal),
    [namespace, name, appNamespace, appName, project],
  );
  const { range, setRange, data, error } = useHistory(fetcher, REFRESH_INTERVAL);
  // Machines without history, by reason.
  const missing = new Map<string, string[]>();
  data?.machines.forEach((m) => {
    if (m.error) missing.set(m.error, [...(missing.get(m.error) || []), shortName(name, m.name)]);
  });
  return (
    <div style={{ margin: `${spacing[6]}px 0 0` }}>
      <SectionHeader title="HISTORY" action={<RangePicker range={range} onChange={setRange} />} />
      {error && <Note error>{error}</Note>}
      {data && <ClusterCharts cluster={name} view={data} focus={focus} onFocus={onFocus} />}
      {data && <MemoryHint />}
      {[...missing].map(([reason, names]) => (
        <div key={reason} style={{ marginTop: spacing[2], fontSize: fontSize.xs, fontFamily: fonts.mono, color: colors.gray500 }}>
          No history for {names.join(', ')}: {reason}
        </div>
      ))}
      {!data && !error && <Loading />}
    </div>
  );
};
