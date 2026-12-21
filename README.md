# argoplane-proxmox

[![CI](https://github.com/pkalin/argoplane-proxmox/actions/workflows/ci.yml/badge.svg)](https://github.com/pkalin/argoplane-proxmox/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/pkalin/argoplane-proxmox/graph/badge.svg)](https://codecov.io/gh/pkalin/argoplane-proxmox)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/pkalin/argoplane-proxmox/badge)](https://scorecard.dev/viewer/?uri=github.com/pkalin/argoplane-proxmox)

An out-of-tree extension for [ArgoPlane](https://github.com/natrontech/argoplane) that shows the Proxmox VE virtual machine behind each Cluster API `ProxmoxMachine` ([CAPMOX](https://github.com/ionos-cloud/cluster-api-provider-proxmox)). It adds two tabs to the ArgoPlane resource view in Argo CD: a "Proxmox" tab on `ProxmoxMachine` (VM state, node, vCPU and CPU use, memory, disks, uptime) and a "Proxmox VMs" table on `Cluster`.

It is read-only. The backend sends only `GET` requests to Proxmox and its token needs only the `VM.Audit` privilege.

This started as [natrontech/argoplane#139](https://github.com/natrontech/argoplane/issues/139). The ArgoPlane maintainers preferred to keep it outside their repository and added support for external extensions to the Helm chart in [#140](https://github.com/natrontech/argoplane/pull/140).

## Install

You need an ArgoPlane chart newer than 1.8.0: support for external extensions ([#140](https://github.com/natrontech/argoplane/pull/140)) was merged after that release. With an older chart, deploy the backend and the init container with your own manifests.

1. Create the token Secret (see [The Proxmox token](#the-proxmox-token)) and, unless the Proxmox certificate comes from a public CA, a ConfigMap with the CA:

   ```bash
   kubectl -n argocd create secret generic argoplane-proxmox-token \
     --from-literal=token-id='argoplane@pve!argoplane' \
     --from-literal=token-secret='<secret>'
   kubectl -n argocd create configmap argoplane-proxmox-ca --from-file=ca.crt=pve-root-ca.pem
   ```

2. Add the `extensions.proxmox` block from [`examples/values.yaml`](examples/values.yaml) to your ArgoPlane chart values, set `PROXMOX_URL`, and upgrade the release. The chart deploys the backend like a built-in one.

3. Connect it to Argo CD. The chart cannot change the Argo CD install, so it writes what is needed to three ConfigMaps, and you copy the entries over by hand:

   | ConfigMap | Copy to |
   |-----------|---------|
   | `argoplane-proxy-config` | `extension.config.proxmox` in `argocd-cm` |
   | `argoplane-rbac-config` | the `proxmox` line in `policy.csv` of `argocd-rbac-cm`, once per role that may use it |
   | `argoplane-ui-init-containers` | the `argoplane-ext-proxmox` container in `server.initContainers` of the argo-cd chart |

   If this is your first ArgoPlane extension, also follow [Argo CD configuration](https://natrontech.github.io/argoplane/deployment/argocd-configuration) in the ArgoPlane docs. It turns on proxy extensions and adds the `extensions` volume to argocd-server.

The backend has to run on the Cluster API management cluster, because it reads `infrastructure.cluster.x-k8s.io/v1alpha2` ProxmoxMachines from the local API server. If your cluster restricts egress, allow the backend to reach the Proxmox API port.

Tested with Argo CD 3.6.6, the ArgoPlane chart from `main` at `e077892`, and a three-node Proxmox VE cluster running four CAPMOX workload clusters.

### Things to know

- The CA goes in as `PROXMOX_CA_PEM` because the ArgoPlane chart cannot mount volumes yet ([#141](https://github.com/natrontech/argoplane/pull/141)). Give the ConfigMap a fixed name: with kustomize, set `disableNameSuffixHash: true`, or the reference breaks. The backend reads the CA and the token at startup, so restart it after changing either.
- If you already run the backend from your own manifests under the name `argoplane-proxmox-backend`, delete that Deployment before installing through the chart. The chart uses a different selector, and Kubernetes does not allow changing it.

## The Proxmox token

Create a dedicated token with privilege separation and a role that has `VM.Audit` only, on the pools (or VMs) that hold the Cluster API machines. Do not reuse the token CAPMOX uses: it can create and delete VMs.

```bash
pveum role add ArgoPlaneVMAudit --privs VM.Audit
pveum user add argoplane@pve
pveum user token add argoplane@pve argoplane --privsep 1
pveum acl modify /pool/<pool> --roles ArgoPlaneVMAudit --tokens 'argoplane@pve!argoplane'
```

Repeat the last command for every pool that holds Cluster API machines, and again when you add a pool. Proxmox hides VMs the token cannot audit, so if a machine shows "Proxmox shows no VM with this ID to the read-only token" while its VM is running, a missing grant on its pool is the first thing to check. On a 403 the backend logs a warning with the API path.

## How a request is checked

The browser sends only the namespace and name of the object. For each request the backend:

1. Validates both names and, when `NAMESPACE_PATTERN` is set, matches the namespace against it.
2. Reads the Application from the `Argocd-Application-Name` header, in the namespaces listed in `APPLICATION_NAMESPACES`. The requested namespace must be the Application's destination namespace or the namespace of one of its resources. With `CLUSTER_NAME` or `CLUSTER_SERVER` set, an Application that deploys to another cluster is refused.
3. Reads the ProxmoxMachine from the API server and takes the VM ID from `spec.virtualMachineID`. A VM ID in the query string is ignored.
4. Checks that `spec.providerID` is `proxmox://<uuid>`. Without one the tab says the machine has no providerID yet and Proxmox is not asked.
5. Finds the VM in `/cluster/resources`, reads its configuration and compares the SMBIOS UUID with the UUID in `providerID`. Proxmox reuses free VM IDs, so a mismatch means the ID now belongs to another VM and nothing about that VM is returned.
6. Reads the VM's current status.

Each request has a 45 second deadline and each Kubernetes API call 10 seconds. The Cluster tab reads `/cluster/resources` once for all machines and stops at 50.

The Proxmox client verifies TLS against the configured CA or the system roots, has no option to skip verification, never follows redirects and does not pass Proxmox error bodies to the browser.

## Configuration

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `PORT` | no | `8087` | HTTP port |
| `LOG_LEVEL` | no | `info` | Log level |
| `PROXMOX_URL` | yes | | Proxmox VE API, `https://host:8006`. Plain http is refused. |
| `PROXMOX_TOKEN_ID` | yes | | API token ID, `user@realm!name` |
| `PROXMOX_TOKEN_SECRET` | yes | | API token secret |
| `PROXMOX_CA_FILE` | no | | PEM file with the CA that signed the Proxmox certificate |
| `PROXMOX_CA_PEM` | no | | The same CA as PEM text, for when you cannot mount a file. Added to `PROXMOX_CA_FILE` when both are set. |
| `APPLICATION_NAMESPACES` | no | `ARGOCD_NAMESPACE` | Comma-separated namespaces Applications are read from |
| `ARGOCD_NAMESPACE` | no | backend's namespace | Used when `APPLICATION_NAMESPACES` is empty |
| `NAMESPACE_PATTERN` | no | | Regular expression every requested namespace must match |
| `CLUSTER_NAME` | no | | Refuse Applications whose `spec.destination.name` differs |
| `CLUSTER_SERVER` | no | | Refuse Applications whose `spec.destination.server` differs |

The backend serves `GET /api/v1/machine?namespace=&name=` and `GET /api/v1/cluster?namespace=&name=` behind Argo CD's extension proxy at `/extensions/proxmox/`. Give users the permission `p, role:developer, extensions, invoke, proxmox, allow`.

The backend needs `get` on `applications.argoproj.io` in the Argo CD namespace and `get`, `list` on `proxmoxmachines.infrastructure.cluster.x-k8s.io` in the cluster. In the example values these are `rbac.namespacedRules` (a Role) and `rbac.rules` (a ClusterRole). If your Applications also live in other namespaces, list those in `APPLICATION_NAMESPACES` and move the Applications rule to `rbac.rules`.

## Development

```bash
cd backend && go test ./...
cd ui && npm ci && npm run build   # writes dist/extension-proxmox.js
```

The UI imports `@argoplane/shared`, which ArgoPlane has not published to npm. A copy of its `src` is vendored in `ui/shared` (Apache-2.0, from natrontech/argoplane main). The bundle registers its tabs with `registerArgoPlaneResourceTab`, which writes to `window.__argoplane_resource_tabs`.

Images are built by `.github/workflows/release.yml` on a `v*` tag and pushed to `ghcr.io/pkalin/argoplane-proxmox-backend` and `ghcr.io/pkalin/argoplane-proxmox-ui`.

## Verify the images

Each image has an SPDX SBOM and SLSA provenance attached, and its digest is signed with cosign using the release workflow's GitHub identity (there is no key to distribute).

```bash
IMAGE=ghcr.io/pkalin/argoplane-proxmox-backend:0.1.0
cosign verify "$IMAGE" \
  --certificate-identity https://github.com/pkalin/argoplane-proxmox/.github/workflows/release.yml@refs/tags/v0.1.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
docker buildx imagetools inspect "$IMAGE" --format '{{ json .SBOM }}'
```

## Not supported

Actions on the VM (start, stop, console).

## Licence

Apache-2.0. The vendored `ui/shared` code and the structure of the extension come from ArgoPlane.
