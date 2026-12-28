import type { Status } from '@argoplane/shared';
import type { GuestView, MachineView, Source } from './types';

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

export function sourceName(source?: Source): string {
  return source === 'prometheus' ? 'Prometheus' : 'Proxmox';
}

// All disks of a VM, or only its root disk when Prometheus is the source.
export function diskTotal(m: MachineView): number {
  if (m.source === 'prometheus') return m.rootDiskBytes || 0;
  return (m.disks || []).reduce((sum, d) => sum + (d.sizeBytes || 0), 0);
}

export function isProblem(m: MachineView): boolean {
  return vmStatus(m) !== 'healthy';
}

// Problems first, then the control plane, then by name.
export function sortMachines(machines: MachineView[]): MachineView[] {
  const rank = (m: MachineView) => (isProblem(m) ? 0 : m.controlPlane ? 1 : 2);
  return [...machines].sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}

export interface Summary {
  total: number;
  problems: number;
  cpus: number;
  memoryBytes: number;
  memoryUsedBytes: number;
  diskBytes: number;
}

export function summarize(machines: MachineView[]): Summary {
  const sum = (f: (m: MachineView) => number | undefined) => machines.reduce((n, m) => n + (f(m) || 0), 0);
  return {
    total: machines.length,
    problems: machines.filter(isProblem).length,
    cpus: sum((m) => m.cpus),
    memoryBytes: sum((m) => m.memoryBytes),
    memoryUsedBytes: sum((m) => m.memoryUsedBytes),
    // A machine that could not be read in full counts in no sum.
    diskBytes: sum((m) => (m.error ? 0 : diskTotal(m))),
  };
}

export interface HostPlacement {
  host: string;
  controlPlanes: number;
  workers: number;
  // Without this host, less than a majority of the control plane is left.
  breaksQuorum: boolean;
}

// How the machines are spread over the Proxmox hosts. Machines without a known
// host are left out, but still count towards the size of the control plane.
export function placement(machines: MachineView[]): HostPlacement[] {
  const total = machines.filter((m) => m.controlPlane).length;
  const majority = Math.floor(total / 2) + 1;
  const hosts = new Map<string, HostPlacement>();
  for (const m of machines) {
    if (!m.node) continue;
    const h = hosts.get(m.node) || { host: m.node, controlPlanes: 0, workers: 0, breaksQuorum: false };
    if (m.controlPlane) h.controlPlanes++;
    else h.workers++;
    hosts.set(m.node, h);
  }
  // One control plane machine per host is the best spread there is, so only
  // hosts with two or more are worth a warning.
  for (const h of hosts.values()) {
    h.breaksQuorum = h.controlPlanes > 1 && total - h.controlPlanes < majority;
  }
  return [...hosts.values()].sort((a, b) => a.host.localeCompare(b.host));
}

export function movedFrom(m: MachineView): string | undefined {
  return m.node && m.expectedNode && m.node !== m.expectedNode ? m.expectedNode : undefined;
}

// The name of a machine without its cluster's name in front.
export function shortName(cluster: string, name: string): string {
  return name.startsWith(`${cluster}-`) ? name.slice(cluster.length + 1) : name;
}

export interface HostGroup {
  host: string;
  machines: MachineView[];
}

// The machines by Proxmox host, in the order they come in. A machine that could
// not be read counts for the host its ProxmoxMachine records.
export function byHost(machines: MachineView[]): HostGroup[] {
  const groups = new Map<string, MachineView[]>();
  for (const m of machines) {
    const host = m.node || m.expectedNode || 'no host known';
    groups.set(host, [...(groups.get(host) || []), m]);
  }
  return [...groups].map(([host, ms]) => ({ host, machines: ms })).sort((a, b) => a.host.localeCompare(b.host));
}

// The part of a whole, undefined when either is unknown.
export function shareOf(part?: number, whole?: number): number | undefined {
  return part !== undefined && whole ? part / whole : undefined;
}

// The guest values of a machine as text. A missing series is unknown, never zero.
export function guestText(g: GuestView, size: (n: number) => string) {
  const memory = (n?: number) => (n === undefined ? 'unknown' : size(n));
  const requestedMemory = memory(g.memoryRequestedBytes);
  const requestedCpu = g.cpuRequested === undefined ? 'unknown' : String(Number(g.cpuRequested.toFixed(2)));
  const noRequests = g.memoryRequestedBytes === undefined && g.cpuRequested === undefined;
  return {
    used: memory(g.memoryUsedBytes),
    requestedMemory,
    requestedCpu,
    // Both in one cell, with a single "unknown" when neither is known.
    requests: noRequests ? 'unknown' : `${requestedMemory}, ${requestedCpu} CPU`,
  };
}

export function memoryShare(m: MachineView): number | undefined {
  return !m.error && m.memoryBytes ? (m.memoryUsedBytes || 0) / m.memoryBytes : undefined;
}
