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

- Live values, refreshed every 30 seconds while the tab is visible. The backend keeps what it read for `CACHE_TTL` (10 seconds by default), so several viewers of a cluster cost one read.
- With Prometheus, each machine also shows the memory in use inside the VM, without file cache, and the memory and CPU its pods request, see [Pro: Prometheus](#pro-prometheus).
- Read-only: `GET` requests to Proxmox with a `VM.Audit` token, or queries to Prometheus. No VM actions (start, stop, console).
- The values above are what the Proxmox API gives. Prometheus can replace the API and gives fewer of them, see [Requirements](#requirements).
- Users see only the VMs of namespaces their Application manages, see [Security](#security).

## Requirements

Always needed:

- ArgoPlane chart 1.9.0 or newer
- The backend runs on the Cluster API management cluster
- CAPMOX with `infrastructure.cluster.x-k8s.io/v1alpha2`
- One source of VM data, the Proxmox API or Prometheus. The backend does not start without one.

### Minimum: Proxmox API

- The backend can reach the Proxmox API (8006)
- A token with `VM.Audit` on every pool with Cluster API machines
- The CA of the API certificate, if it is not a public one

This gives everything under [Features](#features). A VM is shown only if its SMBIOS UUID matches the `providerID` of the machine.

### Pro: Prometheus

Prometheus adds what runs inside the VMs, and can replace the Proxmox API.

- Version 0.3.0 or newer of this extension
- A Prometheus query API (Prometheus, Mimir or compatible) that the backend can reach. The ArgoPlane chart restricts only incoming traffic of the backend. If your cluster restricts egress too, allow the pods labelled `app.kubernetes.io/name: argoplane-proxmox-backend` to reach it, besides DNS and the Kubernetes API.
- For the memory in use and the pod requests, from every workload cluster and in the same Prometheus:
  - [node_exporter](https://github.com/prometheus/node_exporter) on each node: `node_memory_MemTotal_bytes` and `node_memory_MemAvailable_bytes`
  - [kube-state-metrics](https://github.com/kubernetes/kube-state-metrics): `kube_pod_container_resource_requests` and `kube_pod_status_phase`, both. Check that an allowlist of series does not drop them
  - a `cluster` label on these series whose value is the name of the Cluster API Cluster
  - the node name, which is the name of the machine, in `instance` on node_exporter series and in `node` on kube-state-metrics series. Many setups put an address in `instance`; relabel it, or name another label with `PROMETHEUS_NODE_EXPORTER_NODE_LABEL`
- To run without the Proxmox API: [prometheus-pve-exporter](https://github.com/prometheus-pve/prometheus-pve-exporter) 3.8.0 or newer, with `PVEAuditor` on `/` for its user (and its token, if the token has separate privileges), its cluster collectors on (`status` and `resources`, on by default) and its series in that Prometheus.
- The pve series of one Proxmox cluster only. If one Prometheus or tenant holds several, `PROMETHEUS_PVE_SELECTOR` is needed to pick one, for example `job="pve-a"`. The backend ignores `instance` and `job` so that a replaced exporter pod does not interrupt anything, which also means it cannot tell two Proxmox clusters apart by itself: VMs with the same ID, name and host name would be merged. The `cluster` label of these series says where the exporter runs, not which cluster a VM is in. Select by a label that survives a restart of the exporter, not by a pod address.

Without `PROXMOX_URL`, VM data comes from the series of the exporter. The tab says so and leaves out what they cannot give:

| | |
|---|---|
| Shown | host, state, lock, HA state, tags, CPU, memory in use and assigned, uptime; charts of CPU, memory, network and disk |
| Shown instead of the disk list | size of the root disk |
| Missing | disk list, sockets, cores, CPU type, pool, QMP status (a paused VM looks running), memory on the host and waiting times |
| Weaker | identity check: the series have no SMBIOS UUID, so a VM is shown if `pve_guest_info` has its ID only under the name of the ProxmoxMachine and on one host |

With `PROXMOX_URL` set, VM data comes from the API, and Prometheus is queried only for what runs inside the VMs.

The other label names are settings: `PROMETHEUS_CLUSTER_LABEL` and `PROMETHEUS_KUBE_STATE_METRICS_NODE_LABEL`. If the label value of a cluster is not its name, or two Clusters in different namespaces have the same name, list them in `PROMETHEUS_CLUSTER_VALUES`, for example `team-a/ci=ci-a,team-b/ci=ci-b`. The backend does not start when two Clusters in the list have the same value, and a Cluster outside the list whose name is one of these values shows no guest data. A value without a series is shown as unknown, never as zero. Requests are those of the containers of pods that have not finished; init containers, including sidecars, and pod overhead are not counted.

Tested with Argo CD 3.6.7, ArgoPlane chart 1.9.0-rc.1, three Proxmox VE nodes, four workload clusters.

## Install

For Prometheus without the Proxmox API, skip steps 1 and 2, and in step 3 set `PROMETHEUS_URL` instead of `PROXMOX_URL` and remove the three `PROXMOX_` entries of `extraEnv`.

1. Create a Proxmox token. Do not reuse the CAPMOX token, it can delete VMs. Run the last two commands for every pool with Cluster API machines. Both are needed, because a token never has more rights than its user:

   ```bash
   pveum role add ArgoPlaneVMAudit --privs VM.Audit
   pveum user add argoplane@pve
   pveum user token add argoplane@pve argoplane --privsep 1
   pveum acl modify /pool/<pool> --roles ArgoPlaneVMAudit --users argoplane@pve
   pveum acl modify /pool/<pool> --roles ArgoPlaneVMAudit --tokens 'argoplane@pve!argoplane'
   ```

   Proxmox returns the name of a VM's pool only with `Pool.Audit`. To see it in the `ProxmoxMachine` tab, create the role with `--privs VM.Audit,Pool.Audit`. Everything else works without it.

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
| Pool shows "-" | The VM is in no pool, or the role has no `Pool.Audit`, see step 1 of [Install](#install) |
| "UUID differs from providerID" | Proxmox reused the VM ID for another VM |
| "Prometheus has no VM with this ID" | The exporter does not see the VM, or `PROMETHEUS_PVE_SELECTOR` or `PROMETHEUS_ORG_ID` is wrong |
| "Prometheus has several names for this VM ID", "shows this VM on several hosts" | Another Proxmox cluster has the same ID: set `PROMETHEUS_PVE_SELECTOR`. After a rename or migration that met an exporter restart it goes away within minutes |
| "its name differs" | The VM with this ID has another name than the ProxmoxMachine |
| Memory in use or requests "unknown" | The series is missing: check the `cluster` and node labels, the allowlist of kube-state-metrics and `PROMETHEUS_ORG_ID` |
| "gives the name of this cluster to another one" | `PROMETHEUS_CLUSTER_VALUES` lists this name as the value of another Cluster. Correct that entry, or add one for this Cluster with its own value |
| "application deploys to a cluster this backend does not serve" | The Application's destination differs from `CLUSTER_NAME` and `CLUSTER_SERVER` |
| New CA or token has no effect | Both are read at startup, restart the backend |
| CA ConfigMap not found | Kustomize added a hash, set `disableNameSuffixHash: true` |
| Upgrade fails on an immutable selector | A Deployment `argoplane-proxmox-backend` from your own manifests exists, delete it first |

## Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `PROXMOX_URL` | off | `https://host:8006`, no plain http. Set this, `PROMETHEUS_URL` or both |
| `PROXMOX_TOKEN_ID` | required with `PROXMOX_URL` | `user@realm!name`. A token without `PROXMOX_URL` is refused |
| `PROXMOX_TOKEN_SECRET` | required with `PROXMOX_URL` | |
| `PROXMOX_CA_PEM` | system roots | CA as PEM text |
| `PROXMOX_CA_FILE` | system roots | CA as a file, mounted with `volumes` and `volumeMounts` of the extension in the chart. Set this or `PROXMOX_CA_PEM` |
| `PROMETHEUS_URL` | off | Base of the query API, with its path prefix if it has one, such as `http://mimir-gateway.mimir.svc/prometheus` |
| `PROMETHEUS_ORG_ID` | off | Sent as `X-Scope-OrgID`, the tenant in Mimir |
| `PROMETHEUS_TOKEN_FILE` | off | File with a bearer token, read for every query. Needs `https` |
| `PROMETHEUS_CA_FILE` | system roots | CA of Prometheus as a file |
| `PROMETHEUS_PVE_SELECTOR` | off | Label matchers added to every query, such as `job="pve"` |
| `CACHE_TTL` | `10s` | How long a read from Proxmox or Prometheus is used again, per pod. `0` turns it off. With the Proxmox API the view of a single machine is always read |
| `PROMETHEUS_CLUSTER_LABEL` | `cluster` | Label of node_exporter and kube-state-metrics series that names the cluster |
| `PROMETHEUS_CLUSTER_VALUES` | Cluster name | `namespace/name=value,...` for Clusters whose label value is not their name |
| `PROMETHEUS_NODE_EXPORTER_NODE_LABEL` | `instance` | Label of node_exporter series that holds the node name |
| `PROMETHEUS_KUBE_STATE_METRICS_NODE_LABEL` | `node` | Label of kube-state-metrics series that holds the node name |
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
- With the Proxmox API, VM data is returned only if the VM's SMBIOS UUID matches `spec.providerID`.
- With Prometheus, the check is by VM ID and name, which is weaker: a VM that took over both the ID and the name of a machine passes it. A machine without `providerID` is not looked up.
- With Prometheus, anyone who can write series to the tenant the backend reads can change what the tab shows. Keep workload clusters from writing into it.
- With Prometheus, the backend builds every query itself and narrows it to the VM IDs of the machines, and to whether their hosts are up.
- Charts start when the ProxmoxMachine and its VM were created. Proxmox keeps history by VM ID, so older values can belong to an earlier VM with the same ID. From Prometheus they start at least five minutes after the ProxmoxMachine was created (up to two hours in the 7 day charts), and leave out every time and window in which the VM ID had another name.
- Memory in use and pod requests come from inside the workload cluster, so whoever administers it can make them up. They are matched by the cluster label and the machine name, and shown only for machines whose VM passed the check above. Clusters in different namespaces with the same name share a label value unless `PROMETHEUS_CLUSTER_VALUES` separates them.
- The cache holds what was read from Proxmox and Prometheus, never a response: every request is authorized and reads the ProxmoxMachine again. Failed reads are not kept. The log line of a request says how many reads it did not make itself (`cached_reads`).
- TLS certificates are always verified and redirects are not followed. Proxmox needs `https`; Prometheus may use plain `http`, without a token.
- At most 10 calls to Proxmox and 10 to Prometheus run at once per backend pod, and at most 5 of each for one user.

Images are signed with cosign and carry an SBOM and SLSA provenance:

```bash
cosign verify ghcr.io/pkalin/argoplane-proxmox-backend:0.3.0 \
  --certificate-identity https://github.com/pkalin/argoplane-proxmox/.github/workflows/release.yml@refs/tags/v0.3.0 \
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
