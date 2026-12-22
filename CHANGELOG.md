# Changelog

Versions follow [Semantic Versioning](https://semver.org).

## [0.1.0] - 2026-12-22

First release.

### Added

- `ProxmoxMachine` tab: state, host, CPU, memory, disks, pool and tags of the VM behind the machine
- `Cluster` tab: all machines of a cluster, each linked to its `ProxmoxMachine` ([#6](https://github.com/pkalin/argoplane-proxmox/pull/6), [#8](https://github.com/pkalin/argoplane-proxmox/pull/8))
- Images for amd64 and arm64, signed with cosign, with SBOM and SLSA provenance

[0.1.0]: https://github.com/pkalin/argoplane-proxmox/releases/tag/v0.1.0
