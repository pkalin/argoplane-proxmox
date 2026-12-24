export interface Disk {
  slot: string;
  storage: string;
  volume: string;
  sizeBytes: number;
}

// What the workload cluster reports about the machine's node. A missing value is
// unknown.
export interface GuestView {
  memoryUsedBytes?: number;
  memoryRequestedBytes?: number;
  cpuRequested?: number;
  error?: string;
}

// Set by the backend when the VM data comes from Prometheus, not the Proxmox API.
export type Source = 'prometheus';

export interface MachineView {
  namespace: string;
  name: string;
  vmid?: number;
  providerID?: string;
  expectedNode?: string;
  controlPlane?: boolean;
  group?: string;
  addresses?: string[];
  node?: string;
  vmName?: string;
  pool?: string;
  tags?: string[];
  state?: string;
  qmpStatus?: string;
  lock?: string;
  uptimeSeconds?: number;
  cpus?: number;
  sockets?: number;
  cores?: number;
  cpuType?: string;
  cpuUsage: number;
  memoryBytes?: number;
  memoryUsedBytes?: number;
  disks?: Disk[];
  guest?: GuestView;
  source?: Source;
  // Only from Prometheus, which has no disk list but knows these.
  rootDiskBytes?: number;
  haState?: string;
  error?: string;
}

export interface ClusterView {
  namespace: string;
  cluster: string;
  machines: MachineView[];
  truncated?: boolean;
  source?: Source;
}

export type HistoryRange = 'hour' | 'day' | 'week';

// null is a gap: Proxmox recorded nothing.
export interface HistoryPoint {
  time: number;
  cpu: number | null;
  cpuPeak: number | null;
  mem: number | null;
  maxMem: number | null;
  netIn: number | null;
  netOut: number | null;
  diskRead: number | null;
  diskWrite: number | null;
  memHost: number | null;
  // Percent of time.
  waitCPU: number | null;
  waitMem: number | null;
  waitDisk: number | null;
}

export interface HistoryView {
  range: HistoryRange;
  points: HistoryPoint[];
  // Average and maximum over the whole range, by the name of the value.
  stats?: Partial<Record<keyof HistoryPoint, { avg: number; max: number }>>;
  error?: string;
  source?: Source;
}

// Values belong to the times of the ClusterHistoryView and are fractions.
export interface MachineHistory {
  name: string;
  cpu: (number | null)[];
  mem: (number | null)[];
  // Averages of all samples; the values above do not weigh the same.
  cpuAvg: number | null;
  memAvg: number | null;
  error?: string;
}

export interface ClusterHistoryView {
  range: HistoryRange;
  times: number[];
  machines: MachineHistory[];
  truncated?: boolean;
  source?: Source;
}

// A resource and the Application it is shown in.
export interface AppScope {
  namespace: string;
  name: string;
  appNamespace: string;
  appName: string;
  project: string;
}

export interface ExtensionProps {
  resource: any;
  tree: any;
  application: any;
}
