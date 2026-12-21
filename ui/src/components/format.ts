import { Status } from '@argoplane/shared';
import { MachineView } from '../types';

export function bytes(n?: number): string {
  if (!n || n <= 0) return '-';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 10 || i === 0 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`;
}

export function uptime(sec?: number): string {
  if (!sec || sec <= 0) return '-';
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}

export function percent(fraction?: number): string {
  if (fraction === undefined || fraction < 0) return '-';
  return `${(fraction * 100).toFixed(1)}%`;
}

export function vmStatus(m: MachineView): Status {
  if (m.error) return 'unknown';
  if (m.lock) return 'in-progress';
  switch (m.state) {
    case 'running':
      return m.qmpStatus && m.qmpStatus !== 'running' ? 'degraded' : 'healthy';
    case 'stopped':
      return 'failed';
    default:
      return 'unknown';
  }
}

export function stateLabel(m: MachineView): string {
  if (m.error) return 'unknown';
  let s = m.state || 'unknown';
  if (m.qmpStatus && m.qmpStatus !== m.state) s += ` (${m.qmpStatus})`;
  if (m.lock) s += `, lock ${m.lock}`;
  return s;
}

export function diskTotal(m: MachineView): number {
  return (m.disks || []).reduce((sum, d) => sum + (d.sizeBytes || 0), 0);
}
