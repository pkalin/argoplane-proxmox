import type { HistoryRange, MachineHistory } from './types';

export const RANGES: { value: HistoryRange; label: string }[] = [
  { value: 'hour', label: '1h' },
  { value: 'day', label: '24h' },
  { value: 'week', label: '7d' },
];

export type Value = number | null;

// Ticks from zero to a rounded top at or above max, about four steps. Bytes
// step in powers of two, so that labels stay whole KiB, MiB and GiB.
export function ticks(max: number, binary: boolean): number[] {
  const raw = max / 4;
  let step: number;
  if (binary) {
    step = 2 ** Math.ceil(Math.log2(raw));
  } else {
    const p = 10 ** Math.floor(Math.log10(raw));
    const f = raw / p;
    step = (f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10) * p;
  }
  const n = Math.ceil(Number((max / step).toPrecision(12)));
  return Array.from({ length: n + 1 }, (_, i) => Number((i * step).toPrecision(12)));
}

// The largest value of all series, and at least floor, so that an idle VM does
// not get a chart full of noise.
export function top(series: Value[][], floor: number): number {
  return series.flat().reduce<number>((m, v) => Math.max(m, v ?? 0), floor);
}

export interface Stats {
  avg: number;
  max: number;
}

// Average and maximum of a series, or null without any value.
export function stats(values: Value[]): Stats | null {
  const known = values.filter((v) => v !== null);
  if (known.length === 0) return null;
  return { avg: known.reduce((a, v) => a + v, 0) / known.length, max: top([known], 0) };
}

// An SVG path that breaks wherever a value is missing. A single value between
// two gaps becomes a dot.
export function linePath(values: Value[], x: (i: number) => number, y: (v: number) => number): string {
  let d = '';
  values.forEach((v, i) => {
    if (v === null) return;
    const at = `${x(i).toFixed(1)},${y(v).toFixed(1)}`;
    const starts = i === 0 || values[i - 1] === null;
    const ends = i === values.length - 1 || values[i + 1] === null;
    d += starts ? `M${at}` : `L${at}`;
    if (starts && ends) d += 'h0';
  });
  return d;
}

// Index of the closest of some sorted times.
export function nearest(times: number[], time: number): number {
  let best = 0;
  times.forEach((t, i) => {
    if (Math.abs(t - time) < Math.abs(times[best] - time)) best = i;
  });
  return best;
}

export interface MachineLine {
  // Undefined for the average of the machines without a line of their own.
  name?: string;
  others?: number;
  values: Value[];
  avg: number;
}

// The lines of a cluster chart. More than `limit` + 1 machines would be a
// tangle, so only the busiest `limit` get a line and the rest share one.
export function machineLines(machines: MachineHistory[], metric: 'cpu' | 'mem', limit = 5): MachineLine[] {
  const known = machines
    .map((m) => ({ name: m.name, values: m[metric], avg: m[`${metric}Avg`] }))
    .filter((m): m is typeof m & { avg: number } => m.avg !== null);
  if (known.length <= limit + 1) return known;
  const ranked = [...known].sort((a, b) => b.avg - a.avg);
  const rest = ranked.slice(limit);
  return [
    ...ranked.slice(0, limit),
    // Every machine counts the same, as in the values.
    { others: rest.length, avg: stats(rest.map((m) => m.avg))!.avg, values: rest[0].values.map((_, i) => stats(rest.map((m) => m.values[i]))?.avg ?? null) },
  ];
}
