import * as React from 'react';
import { colors, fonts, fontSize, radius, spacing, statusColor } from '@argoplane/shared';
import { MACHINE } from '../nodeLink';
import { HostPlacement, byHost, memoryShare, shortName, vmStatus } from '../overview';
import { MachineView } from '../types';
import { bytes, percent, stateLabel } from './format';
import { NodeLink } from './NodeLink';

interface Props {
  cluster: string;
  machines: MachineView[];
  placement: HostPlacement[];
  openable: Set<string>;
  focus: string | null;
  onFocus: (name: string | null) => void;
}

const MIN_HEIGHT = 30;

/** One column per Proxmox host with its machines as tiles. */
export const HostMap: React.FC<Props> = ({ cluster, machines, placement, openable, focus, onFocus }) => {
  const groups = byHost(machines);
  const largest = Math.max(1, ...machines.map((m) => m.memoryBytes || 0));
  // Full columns get flatter tiles, so that the map fits on a screen.
  const tallest = Math.max(...groups.map((g) => g.machines.length)) > 6 ? 44 : 64;
  return (
    <div style={{ margin: `${spacing[3]}px 0 ${spacing[5]}px` }}>
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: spacing[3] }}>
        {groups.map(({ host, machines: ms }) => {
          const p = placement.find((h) => h.host === host);
          return (
            <div key={host} style={{ ...card, borderColor: p?.breaksQuorum ? colors.yellowText : colors.gray200 }}>
              <div style={header}>
                <span style={{ fontWeight: 600, color: colors.gray800 }}>{host}</span>
                <span style={{ color: colors.gray500 }}>{hostLabel(ms)}</span>
              </div>
              {ms.map((m) => (
                <Tile key={m.name} m={m} label={shortName(cluster, m.name)} open={openable.has(m.name)}
                  height={Math.max(MIN_HEIGHT, Math.round(((m.memoryBytes || 0) / largest) * tallest))}
                  dim={focus !== null && focus !== m.name} onFocus={onFocus} />
              ))}
            </div>
          );
        })}
      </div>
      <div style={{ ...small, marginTop: spacing[2], color: colors.gray400, display: 'flex', flexWrap: 'wrap', columnGap: spacing[4] }}>
        <span>Height: assigned memory</span>
        {machines.some((m) => m.controlPlane) && <span style={{ fontWeight: 600 }}>Bold: control plane</span>}
        <span><Swatch color={colors.orange200} />memory used, with file cache</span>
        <span><Swatch color={colors.blueText} />CPU used</span>
      </div>
    </div>
  );
};

function hostLabel(machines: MachineView[]): string {
  const controlPlanes = machines.filter((m) => m.controlPlane).length;
  const workers = machines.length - controlPlanes;
  const parts = [];
  if (controlPlanes) parts.push(`${controlPlanes} control plane`);
  if (workers) parts.push(`${workers} worker${workers > 1 ? 's' : ''}`);
  return parts.join(', ');
}

const Swatch: React.FC<{ color: string }> = ({ color }) => (
  <span style={{ display: 'inline-block', width: 8, height: 8, background: color, marginRight: 4 }} />
);

interface TileProps {
  m: MachineView;
  label: string;
  open: boolean;
  height: number;
  dim: boolean;
  onFocus: (name: string | null) => void;
}

const Tile: React.FC<TileProps> = ({ m, label, open, height, dim, onFocus }) => {
  const memory = memoryShare(m);
  const healthy = vmStatus(m) === 'healthy';
  const title = m.error ? `${m.name}\n${m.error}` : [
    m.name, stateLabel(m), `CPU ${percent(m.cpuUsage)} of ${m.cpus ?? '-'}`, `Memory ${bytes(m.memoryUsedBytes)} of ${bytes(m.memoryBytes)}`,
  ].join('\n');
  const content = (
    <>
      <span style={{ ...fill, height: '100%', background: colors.orange200, width: `${Math.min(1, memory || 0) * 100}%` }} />
      <span style={{ ...fill, height: 3, background: colors.blueText, width: `${m.error ? 0 : Math.min(1, m.cpuUsage) * 100}%` }} />
      <span style={text}>
        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', fontWeight: m.controlPlane ? 600 : 400 }}>{label}</span>
        <span style={{ color: healthy ? colors.gray600 : colors.redText }}>
          {healthy ? percent(memory) : stateLabel(m)}
        </span>
      </span>
    </>
  );
  const style: React.CSSProperties = {
    ...tile, height, opacity: dim ? 0.35 : 1, borderLeft: `4px solid ${statusColor(vmStatus(m))}`,
  };
  return (
    <div onMouseEnter={() => onFocus(m.name)} onMouseLeave={() => onFocus(null)}>
      {open
        ? <NodeLink kind={MACHINE} namespace={m.namespace} name={m.name} title={title} style={style}>{content}</NodeLink>
        : <div title={title} style={style}>{content}</div>}
    </div>
  );
};

const small: React.CSSProperties = { fontSize: fontSize.xs, fontFamily: fonts.mono };
const card: React.CSSProperties = {
  display: 'flex', flexDirection: 'column', gap: spacing[1], minWidth: 0, padding: spacing[3],
  background: colors.gray50, border: '1px solid', borderRadius: radius.md,
};
const header: React.CSSProperties = {
  ...small, display: 'flex', justifyContent: 'space-between', gap: spacing[2], marginBottom: spacing[1],
};
const tile: React.CSSProperties = {
  position: 'relative', display: 'block', boxSizing: 'border-box', overflow: 'hidden', textDecoration: 'none',
  color: colors.gray800, background: colors.white, border: `1px solid ${colors.gray200}`, borderRadius: radius.sm,
  transition: 'opacity 0.15s',
};
const fill: React.CSSProperties = { position: 'absolute', left: 0, bottom: 0, transition: 'width 0.3s' };
const text: React.CSSProperties = {
  ...small, position: 'relative', height: '100%', display: 'flex', alignItems: 'center', justifyContent: 'space-between',
  gap: spacing[2], padding: `0 ${spacing[2]}px`, whiteSpace: 'nowrap',
};
