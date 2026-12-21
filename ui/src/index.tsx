import { registerArgoPlaneResourceTab } from '@argoplane/shared';
import { MachinePanel } from './components/MachinePanel';
import { ClusterPanel } from './components/ClusterPanel';

// The ArgoPlane bundle turns these into the ArgoPlane resource tab of each kind.
registerArgoPlaneResourceTab('infrastructure.cluster.x-k8s.io', 'ProxmoxMachine', {
  id: 'proxmox',
  title: 'Proxmox',
  icon: 'fa-server',
  component: MachinePanel,
});

registerArgoPlaneResourceTab('cluster.x-k8s.io', 'Cluster', {
  id: 'proxmox',
  title: 'Proxmox VMs',
  icon: 'fa-server',
  component: ClusterPanel,
});
