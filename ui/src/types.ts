export interface Disk {
  slot: string;
  storage: string;
  volume: string;
  sizeBytes: number;
}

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
  error?: string;
}

export interface ClusterView {
  namespace: string;
  cluster: string;
  machines: MachineView[];
  truncated?: boolean;
}

export interface ExtensionProps {
  resource: any;
  tree: any;
  application: any;
}
