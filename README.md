# argoplane-proxmox

[![CI](https://github.com/pkalin/argoplane-proxmox/actions/workflows/ci.yml/badge.svg)](https://github.com/pkalin/argoplane-proxmox/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/pkalin/argoplane-proxmox/graph/badge.svg)](https://codecov.io/gh/pkalin/argoplane-proxmox)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/pkalin/argoplane-proxmox/badge)](https://scorecard.dev/viewer/?uri=github.com/pkalin/argoplane-proxmox)

Shows the [Proxmox VE](https://www.proxmox.com/) VM behind each [Cluster API](https://cluster-api.sigs.k8s.io/) `ProxmoxMachine` ([CAPMOX](https://github.com/ionos-cloud/cluster-api-provider-proxmox)) in the [Argo CD](https://argo-cd.readthedocs.io/) UI. It is an add-on for [ArgoPlane](https://github.com/natrontech/argoplane), a set of Argo CD UI extensions, and does not work without it.

## Features

**`Cluster`: all its machines.** A map shows which Proxmox host each VM runs on, with its state, memory and CPU, and a warning appears when several control plane machines share a host whose loss would take the control plane majority. The table below lists role, VM ID, state, host, CPU, memory, disks and uptime, problems first, up to 50 machines; a machine that cannot be read stays in the list with the reason. Charts compare CPU and memory of the machines over the last hour, 24 hours or 7 days. Click a machine to open it if it is part of the same Application; a link above its details leads back to the cluster.

![Proxmox VMs tab of a Cluster](docs/cluster.png)

**`ProxmoxMachine`: its VM.** The same values plus pool, tags and each disk with its storage. A notice appears when Proxmox runs the VM on another host than the ProxmoxMachine records, for example after a live migration. Charts show CPU, memory, network and disk over the last hour, 24 hours or 7 days, each with its average and maximum. On Proxmox VE 9 they also show how much memory the VM takes on the host, and how much of the time it waited for the host's CPU, memory or disk. Memory in use includes the file cache inside the VM, because Proxmox counts it, so a high value is normal for Linux.

![Proxmox tab of a ProxmoxMachine](docs/machine.png)

(Sample data.)

- Live values, refreshed every 30 seconds while the tab is visible.
- Read-only: `GET` requests only, with a `VM.Audit` token. No VM actions (start, stop, console).
- Users see only the VMs of namespaces their Application manages, see [Security](#security).

## Requirements

- ArgoPlane chart newer than 1.8.0 (external extensions, [#140](https://github.com/natrontech/argoplane/pull/140))
- The backend runs on the Cluster API management cluster and can reach the Proxmox API (8006)
- CAPMOX with `infrastructure.cluster.x-k8s.io/v1alpha2`

Tested with Argo CD 3.6.7, ArgoPlane chart `main` at `e077892`, three Proxmox VE nodes, four workload clusters.

## Install

1. Create a Proxmox token. Do not reuse the CAPMOX token, it can delete VMs. Run the last two commands for every pool with Cluster API machines. Both are needed, because a token never has more rights than its user:

   ```bash
   pveum role add ArgoPlaneVMAudit --privs VM.Audit
   pveum user add argoplane@pve
   pveum user token add argoplane@pve argoplane --privsep 1
   pveum acl modify /pool/<pool> --roles ArgoPlaneVMAudit --users argoplane@pve
   pveum acl modify /pool/<pool> --roles ArgoPlaneVMAudit --tokens 'argoplane@pve!argoplane'
   ```

2. Create the Secret and the CA ConfigMap (skip the CA if the certificate comes from a public one):

   ```bash
   kubectl -n argocd create secret generic argoplane-proxmox-token \
     --from-literal=token-id='argoplane@pve!argoplane' \
     --from-literal=token-secret='<secret>'
   kubectl -n argocd create configmap argoplane-proxmox-ca --from-file=ca.crt=pve-root-ca.pem
   ```

3. Add [`examples/values.yaml`](examples/values.yaml) to your ArgoPlane values, set `PROXMOX_URL`, upgrade the release.

4. Copy the `proxmox` entries the chart renders into your Argo CD config:

   | From ConfigMap | To |
   |----------------|----|
   | `argoplane-proxy-config` | `argocd-cm` |
   | `argoplane-rbac-config` | `policy.csv` in `argocd-rbac-cm`, one line per role |
   | `argoplane-ui-init-containers` | `server.initContainers` in the argo-cd chart |

   First ArgoPlane extension? Also follow [Argo CD configuration](https://natrontech.github.io/argoplane/deployment/argocd-configuration).

## Troubleshooting

| Problem | Cause |
|---------|-------|
| "Proxmox shows no VM with this ID to the read-only token" | The user or the token has no grant on the VM's pool, or the VM is gone |
| "UUID differs from providerID" | Proxmox reused the VM ID for another VM |
| "application deploys to a cluster this backend does not serve" | The Application's destination differs from `CLUSTER_NAME` and `CLUSTER_SERVER` |
| New CA or token has no effect | Both are read at startup, restart the backend |
| CA ConfigMap not found | Kustomize added a hash, set `disableNameSuffixHash: true` |
| Upgrade fails on an immutable selector | A Deployment `argoplane-proxmox-backend` from your own manifests exists, delete it first |

## Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `PROXMOX_URL` | required | `https://host:8006`, no plain http |
| `PROXMOX_TOKEN_ID` | required | `user@realm!name` |
| `PROXMOX_TOKEN_SECRET` | required | |
| `PROXMOX_CA_PEM` | system roots | CA as PEM text |
| `PROXMOX_CA_FILE` | system roots | CA as a file; the chart cannot mount one yet ([#141](https://github.com/natrontech/argoplane/pull/141)) |
| `APPLICATION_NAMESPACES` | `ARGOCD_NAMESPACE` | Where Applications are read from, comma-separated |
| `ARGOCD_NAMESPACE` | own namespace | Set by the chart |
| `CLUSTER_NAME`, `CLUSTER_SERVER` | off, set in the example | Refuse Applications whose destination matches neither. Without them, an Application on another cluster can read VMs of a namespace with the same name here. |
| `NAMESPACE_PATTERN` | off | Regex every requested namespace must match |
| `PORT` | `8087` | |
| `LOG_LEVEL` | `info` | |

Applications outside the Argo CD namespace: list their namespaces in `APPLICATION_NAMESPACES` and move the `applications` rule from `rbac.namespacedRules` to `rbac.rules`.

## Security

- The backend trusts the identity headers of Argo CD, so only `argocd-server` may reach it. The ArgoPlane chart restricts this with a NetworkPolicy (`networkPolicy.enabled`, on by default). It has no effect if your CNI does not enforce NetworkPolicies.
- The requested namespace must be the destination of the calling Application or hold one of its synced resources, otherwise 403. As in ArgoPlane, access is per namespace: Applications that share one can see each other's machines there.
- The VM ID comes from the ProxmoxMachine in the API server, never from the browser.
- VM data is returned only if the VM's SMBIOS UUID matches `spec.providerID`.
- Charts start when the ProxmoxMachine and its VM were created. Proxmox keeps history by VM ID, so older values can belong to an earlier VM with the same ID.
- TLS is always verified and redirects are not followed.
- At most 10 calls to Proxmox run at once per backend pod, for all users together.

Images are signed with cosign and carry an SBOM and SLSA provenance:

```bash
cosign verify ghcr.io/pkalin/argoplane-proxmox-backend:0.2.0 \
  --certificate-identity https://github.com/pkalin/argoplane-proxmox/.github/workflows/release.yml@refs/tags/v0.2.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Development

```bash
(cd backend && go test ./...)
(cd ui && npm ci && npm test && npm run build)
```

The UI uses ArgoPlane's components from [`@argoplane/shared`](https://www.npmjs.com/package/@argoplane/shared). A `v*` tag builds and publishes both images.

## License

Apache-2.0. Based on ArgoPlane code; background in [argoplane#139](https://github.com/natrontech/argoplane/issues/139).
