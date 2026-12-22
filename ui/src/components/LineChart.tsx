import * as React from 'react';
import { colors, fonts, fontSize, radius, spacing } from '@argoplane/shared';
import { Stats, Value, linePath, nearest, ticks, top } from '../history';
import { HistoryRange } from '../types';

export interface Series {
  // Unique in the chart. Without it the label is.
  id?: string;
  label: string;
  color: string;
  values: Value[];
  // Shown below the chart. The points alone would miss short spikes.
  stats?: Stats;
  // For the legend below a chart with many lines.
  avg?: number;
  // A line that helps to read the others.
  aid?: boolean;
  dashed?: boolean;
}

interface Props {
  title: string;
  times: number[];
  series: Series[];
  range: HistoryRange;
  format: (v: number) => string;
  // The value axis reaches at least this far.
  floor: number;
  binary?: boolean;
  wide?: boolean;
  // For many lines: the legend moves below the chart and takes the place of
  // the statistics. Pointing at an entry brings its line out.
  many?: boolean;
  focus?: string | null;
  onFocus?: (id: string | null) => void;
  hover: number | null;
  onHover: (index: number | null) => void;
}

const idOf = (s: Series) => s.id ?? s.label;

const HEIGHT = 130;
const PAD = { top: 6, right: 8, bottom: 18, left: 64 };
const LABEL_GAP = 90;

function timeLabel(unix: number, range: HistoryRange, full: boolean): string {
  const d = new Date(unix * 1000);
  const time = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
  if (range === 'hour') return time;
  const day = d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
  if (full) return `${day} ${time}`;
  return range === 'week' ? day : time;
}

function useWidth(): [number, (el: HTMLDivElement | null) => void] {
  const [el, setEl] = React.useState<HTMLDivElement | null>(null);
  const [width, setWidth] = React.useState(0);
  React.useEffect(() => {
    if (!el) return;
    setWidth(el.clientWidth);
    const ro = new ResizeObserver(([entry]) => setWidth(Math.floor(entry.contentRect.width)));
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return [width, setEl];
}

export const LineChart: React.FC<Props> = ({ title, times, series: all, range, format, floor, binary, wide, many, focus, onFocus, hover, onHover }) => {
  const [width, ref] = useWidth();
  // Older Proxmox versions do not record every value.
  const series = all.filter((s) => s.values.some((v) => v !== null));
  const values = series.map((s) => s.values);
  const marks = ticks(top(values, floor), !!binary);
  const max = marks[marks.length - 1];
  const t0 = times[0];
  const t1 = times[times.length - 1];
  const plotW = Math.max(width - PAD.left - PAD.right, 1);
  const plotH = HEIGHT - PAD.top - PAD.bottom;
  const xt = (t: number) => PAD.left + (t1 === t0 ? plotW / 2 : ((t - t0) / (t1 - t0)) * plotW);
  const x = (i: number) => xt(times[i]);
  const y = (v: number) => PAD.top + plotH - (v / max) * plotH;
  const labels = t1 === t0 ? 1 : Math.max(2, Math.floor(plotW / LABEL_GAP) + 1);
  // After a change of range the index can point past the new data.
  const at = hover !== null && hover < times.length ? hover : null;
  const focused = series.some((s) => idOf(s) === focus) ? focus : null;
  const opacity = (s: Series) => (focused === null || idOf(s) === focused ? 1 : 0.15);

  const onMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const px = e.clientX - e.currentTarget.getBoundingClientRect().left - PAD.left;
    onHover(nearest(times, t0 + (px / plotW) * (t1 - t0)));
  };

  // The arrow keys move the cursor, for reading values without a mouse.
  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Escape') onHover(null);
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
    e.preventDefault();
    const next = at === null ? times.length - 1 : at + (e.key === 'ArrowLeft' ? -1 : 1);
    onHover(Math.min(times.length - 1, Math.max(0, next)));
  };
  const spoken = at === null ? 'arrow keys read the values' : [
    timeLabel(times[at], range, true),
    ...series.map((s) => `${s.label} ${s.values[at] === null ? 'no value' : format(s.values[at]!)}`),
  ].join(', ');

  return (
    <div style={wide ? { ...box, gridColumn: '1 / -1' } : box}>
      <div style={header}>
        <span style={titleStyle}>
          {title}
          {at !== null && <span style={{ ...legend, marginLeft: spacing[2] }}>{timeLabel(times[at], range, true)}</span>}
        </span>
        {!many && <span style={{ display: 'flex', gap: spacing[3] }}>
          {series.map((s, i) => {
            const v = at === null ? null : values[i][at];
            return (
              <span key={idOf(s)} style={legend}>
                <span style={{ width: 8, height: 8, background: s.color, display: 'inline-block' }} />
                {s.label}{at !== null && ` ${v === null ? '-' : format(v)}`}
              </span>
            );
          })}
        </span>}
      </div>
      <div ref={ref} style={{ position: 'relative', height: HEIGHT }} role="group" tabIndex={0} aria-label={`${title}: ${spoken}`}
        onKeyDown={onKeyDown} onBlur={() => onHover(null)}>
        {width > 0 && (
          <svg width={width} height={HEIGHT} aria-hidden
            style={{ display: 'block', position: 'absolute' }}
            onMouseMove={onMove} onMouseLeave={() => onHover(null)}>
            {marks.map((v) => (
              <g key={v}>
                <line x1={PAD.left} x2={PAD.left + plotW} y1={y(v)} y2={y(v)} stroke={colors.gray200} strokeDasharray={v ? '3 3' : undefined} />
                <text x={PAD.left - 6} y={y(v)} dy="0.32em" textAnchor="end" style={axis}>{format(v)}</text>
              </g>
            ))}
            {Array.from({ length: labels }, (_, i) => {
              const t = labels === 1 ? t0 : t0 + ((t1 - t0) * i) / (labels - 1);
              const anchor = labels === 1 ? 'middle' : i === 0 ? 'start' : i === labels - 1 ? 'end' : 'middle';
              return <text key={i} x={xt(t)} y={HEIGHT - 4} textAnchor={anchor} style={axis}>{timeLabel(t, range, false)}</text>;
            })}
            {series.map((s, i) => (
              <path key={idOf(s)} d={linePath(values[i], x, y)} fill="none" stroke={s.color} opacity={opacity(s)}
                strokeWidth={idOf(s) === focused ? 2.5 : s.aid ? 1 : 1.5}
                strokeDasharray={s.dashed ? '5 4' : undefined} strokeLinejoin="round" strokeLinecap="round" />
            ))}
            {at !== null && (
              <g pointerEvents="none">
                <line x1={x(at)} x2={x(at)} y1={PAD.top} y2={PAD.top + plotH} stroke={colors.gray400} />
                {series.map((s, i) => {
                  const v = values[i][at];
                  return v === null ? null : <circle key={idOf(s)} cx={x(at)} cy={y(v)} r={3} fill={s.color} opacity={opacity(s)} />;
                })}
              </g>
            )}
          </svg>
        )}
      </div>
      <div style={many ? { ...footer, display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(250px, 1fr))' } : footer}>
        {many && series.map((s) => {
          const v = at === null ? s.avg ?? null : s.values[at];
          return (
            <span key={idOf(s)} tabIndex={0}
              onMouseEnter={() => onFocus?.(idOf(s))} onMouseLeave={() => onFocus?.(null)}
              onFocus={() => onFocus?.(idOf(s))} onBlur={() => onFocus?.(null)}
              style={{ ...legend, opacity: Math.max(opacity(s), 0.4), cursor: 'default' }}>
              <span style={{ width: 8, height: 8, background: s.color, display: 'inline-block' }} />
              {s.label}
              <span style={{ whiteSpace: 'pre', color: colors.gray500 }}>{(v === null ? '-' : format(v)).padStart(6)}{at === null && ' avg'}</span>
            </span>
          );
        })}
        {!many && series.map((s) => {
          const st = s.stats;
          return st && <span key={idOf(s)}>{s.label}: avg {format(st.avg)}, max {format(st.max)}</span>;
        })}
      </div>
    </div>
  );
};

const box: React.CSSProperties = {
  background: colors.gray50, border: `1px solid ${colors.gray200}`, borderRadius: radius.md, padding: spacing[3], minWidth: 0,
};
const header: React.CSSProperties = {
  display: 'flex', justifyContent: 'space-between', alignItems: 'baseline', flexWrap: 'wrap', marginBottom: spacing[1],
};
const titleStyle: React.CSSProperties = {
  fontSize: fontSize.xs, fontWeight: 600, textTransform: 'uppercase', color: colors.gray500,
};
const legend: React.CSSProperties = {
  display: 'inline-flex', alignItems: 'center', gap: 4, fontSize: fontSize.xs, fontFamily: fonts.mono, color: colors.gray600,
};
const footer: React.CSSProperties = {
  display: 'flex', flexWrap: 'wrap', columnGap: spacing[4], marginTop: spacing[2],
  fontSize: fontSize.xs, fontFamily: fonts.mono, color: colors.gray500,
};
const axis: React.CSSProperties = { fontSize: 10, fontFamily: fonts.mono, fill: colors.gray500 };
