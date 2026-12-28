# Changelog

Versions follow [Semantic Versioning](https://semver.org).

## [0.3.0] - 2026-12-28

### Added

- Prometheus as a source of VM data: without `PROXMOX_URL` the backend reads the series of prometheus-pve-exporter 3.8.0 or newer. There is no SMBIOS UUID in them, so a VM is matched by its ID and name, which is weaker. ([#28](https://github.com/pkalin/argoplane-proxmox/pull/28)), ([#29](https://github.com/pkalin/argoplane-proxmox/pull/29))
- With `PROMETHEUS_URL` set, the memory each machine really uses (node_exporter) and what its pods request (kube-state-metrics). If `PROMETHEUS_CLUSTER_VALUES` gives the name of a cluster to another one, the tab says so. ([#31](https://github.com/pkalin/argoplane-proxmox/pull/31)), ([#38](https://github.com/pkalin/argoplane-proxmox/pull/38))
- Reads from Proxmox and Prometheus are cached for 10 seconds, set with `CACHE_TTL`, so what the tab shows can be that much older ([#30](https://github.com/pkalin/argoplane-proxmox/pull/30))

### Changed

- `PROXMOX_URL` and the token are optional. One of the Proxmox API and Prometheus is required. ([#28](https://github.com/pkalin/argoplane-proxmox/pull/28))
- The tab names its source and hides what the source cannot give ([#32](https://github.com/pkalin/argoplane-proxmox/pull/32))

### Fixed

- The line under each row of a table reaches the last column ([#37](https://github.com/pkalin/argoplane-proxmox/pull/37))
- The README names `Pool.Audit` as the right Proxmox needs to return the pool of a VM. It is optional: without it the tab shows "-". ([#39](https://github.com/pkalin/argoplane-proxmox/pull/39))

With the Proxmox API alone no new permission is needed in Proxmox or Kubernetes.

## [0.2.1] - 2026-12-23

### Added

- The log line of a request has its HTTP status and says when the browser left before the answer. A read that ends for that reason is no longer logged as an error. ([#24](https://github.com/pkalin/argoplane-proxmox/pull/24))

### Changed

- The `Cluster` tab makes one call to Proxmox per machine instead of two. State, CPU, memory and uptime come from the VM list, which Proxmox refreshes every few seconds. A VM without a current state there, for example on a host that stopped reporting, is shown as unknown. ([#22](https://github.com/pkalin/argoplane-proxmox/pull/22))
- At most 5 of the 10 calls to Proxmox that run at once can belong to one user, so one user with many tabs open no longer holds up the others ([#23](https://github.com/pkalin/argoplane-proxmox/pull/23))
- The UI uses the final `@argoplane/shared` 1.9.0 ([#25](https://github.com/pkalin/argoplane-proxmox/pull/25))

### Fixed

- The README names ArgoPlane chart 1.9.0 as the oldest supported one and says how to mount a CA file ([#26](https://github.com/pkalin/argoplane-proxmox/pull/26))

No new permission is needed in Proxmox or Kubernetes.

## [0.2.0] - 2026-12-22

### Added

- Map of the Proxmox hosts in the `Cluster` tab, with state, memory and CPU of every machine ([#15](https://github.com/pkalin/argoplane-proxmox/pull/15))
- Charts for the last hour, 24 hours or 7 days: CPU and memory of all machines in the `Cluster` tab; CPU, memory, network, disk and time spent waiting for the host in the `ProxmoxMachine` tab. The last one and the memory taken on the host need Proxmox VE 9. ([#15](https://github.com/pkalin/argoplane-proxmox/pull/15))
- Role or MachineDeployment of each machine, totals of the cluster, and a warning when several control plane machines share a host whose loss would take the majority ([#14](https://github.com/pkalin/argoplane-proxmox/pull/14))
- Link from a machine back to its cluster ([#13](https://github.com/pkalin/argoplane-proxmox/pull/13))
- The backend logs how long each request took ([#17](https://github.com/pkalin/argoplane-proxmox/pull/17))

### Changed

- At most 10 calls to Proxmox run at once per backend pod, for all users together ([#17](https://github.com/pkalin/argoplane-proxmox/pull/17))
- Machines with problems come first in the `Cluster` tab ([#14](https://github.com/pkalin/argoplane-proxmox/pull/14))
- The UI image runs as a non-root user ([#11](https://github.com/pkalin/argoplane-proxmox/pull/11))

### Fixed

- A tab no longer shows the previous machine or cluster, or a short 404, after a click on another one ([#13](https://github.com/pkalin/argoplane-proxmox/pull/13), [#16](https://github.com/pkalin/argoplane-proxmox/pull/16))
- Clusters with more than 50 machines keep their control plane in the list, and the notice about the cut is at the top ([#16](https://github.com/pkalin/argoplane-proxmox/pull/16))
- A rollout of the backend gives running requests 25 seconds to finish instead of 5 ([#17](https://github.com/pkalin/argoplane-proxmox/pull/17))
- A refresh slower than the interval is waited for. Before, the next one cancelled it, and a late answer could replace a newer one. ([#19](https://github.com/pkalin/argoplane-proxmox/pull/19))
- The install steps grant the pool to the Proxmox user too. With the grant on the token alone, a new installation sees no VMs. ([#20](https://github.com/pkalin/argoplane-proxmox/pull/20))
- An Application gives access to a namespace only if that is its destination or holds one of its synced resources. A resource that is only in Git no longer counts. While Argo CD cannot load the manifests, only the destination namespace stays readable. ([#21](https://github.com/pkalin/argoplane-proxmox/pull/21))
- `APPLICATION_NAMESPACES` with only commas no longer allows every namespace ([#17](https://github.com/pkalin/argoplane-proxmox/pull/17))
- The release scans the arm64 images too, not only amd64 ([#11](https://github.com/pkalin/argoplane-proxmox/pull/11))

No new Proxmox permission is needed: `VM.Audit` covers the charts.

## [0.1.0] - 2026-12-22

First release.

### Added

- `ProxmoxMachine` tab: state, host, CPU, memory, disks, pool and tags of the VM behind the machine
- `Cluster` tab: all machines of a cluster, each linked to its `ProxmoxMachine` ([#6](https://github.com/pkalin/argoplane-proxmox/pull/6), [#8](https://github.com/pkalin/argoplane-proxmox/pull/8))
- Images for amd64 and arm64, signed with cosign, with SBOM and SLSA provenance

[0.3.0]: https://github.com/pkalin/argoplane-proxmox/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/pkalin/argoplane-proxmox/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/pkalin/argoplane-proxmox/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/pkalin/argoplane-proxmox/releases/tag/v0.1.0
