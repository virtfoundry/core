# VirtFoundry

> Declarative cloud-native IaaS and private cloud on Kubernetes

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Kubernetes](https://img.shields.io/badge/Kubernetes-v1.28%2B-326CE5?logo=kubernetes)](https://kubernetes.io)
[![KubeVirt](https://img.shields.io/badge/KubeVirt-Native-red)](https://kubevirt.io)
[![Discussions](https://img.shields.io/badge/Discussions-join-brightgreen?logo=github)](https://github.com/virtfoundry/core/discussions)
[![Project](https://img.shields.io/badge/Project-Traction-blueviolet?logo=github)](https://github.com/orgs/virtfoundry/projects/1)

VirtFoundry turns Kubernetes clusters into a multi-tenant private cloud: VPCs, subnets, security groups, VMs, snapshots, IAM, and a web UI — built on KubeVirt and Multus.

Leaving Proxmox (or avoiding raw KubeVirt YAML)? Start with [Why VirtFoundry](https://virtfoundry.github.io/helm-charts/docs/guide/why/) ([source](docs/WHY.md)).

**Website / docs (canonical front door):** [virtfoundry.github.io/helm-charts/docs](https://virtfoundry.github.io/helm-charts/docs/) — Quickstart, topologies, and project docs. Custom domain (`virtfoundry.dev`) is optional later; until then this URL is the official entry point.

## Key features

- **Multi-tenancy** — isolated namespaces per tenant
- **Networking** — VPCs, private subnets, optional public IP pool, security groups (stored as NetworkPolicy; not enforced on VM networks yet), L4 load balancers (VIP, listener, target group)
- **Compute** — KubeVirt VMs, templates, offerings, VM snapshots, noVNC console
- **Storage** — PVC volumes; volume snapshots (CSI `VolumeSnapshot` required — not `local-path`)
- **IAM** — users, roles, API keys (`vfd_live_...`)
- **Kubernetes as a service (VKS)** — tenant clusters with a [Kamaji](https://kamaji.clastix.io/) control plane and KubeVirt VM workers
- **State in CRDs** — `virtfoundry.io` objects are the source of truth, no external database
- **Terraform** — official [provider](https://virtfoundry.github.io/helm-charts/docs/guide/terraform/)
- **Packaging** — official Helm charts

## Quick start

**Under 30 minutes** (cluster already has KubeVirt, Multus, CDI): follow the [Quickstart](https://virtfoundry.github.io/helm-charts/docs/guide/quickstart/).

Full prerequisites and platform setup: [installation guide](https://virtfoundry.github.io/helm-charts/docs/guide/installation/).

```bash
helm repo add virtfoundry https://virtfoundry.github.io/helm-charts
helm repo update

# 1. CRDs (separate release: they hold your data, Helm never deletes them)
helm install virtfoundry-crds virtfoundry/virtfoundry-crds \
  --version 0.13.0 \
  -n virtfoundry-system --create-namespace

# 2. Operator + API + UI in one release
helm install virtfoundry virtfoundry/virtfoundry-platform \
  --version 0.13.0 \
  -n virtfoundry-system \
  --set-string core.secrets.rootPassword='choose-a-strong-password' \
  --set-string core.secrets.jwtSecret="$(openssl rand -hex 32)"
```

Needs Linux nodes with `/dev/kvm`. The chart refuses to install without a root password (12+ chars) and a JWT secret (32+ chars).

Login: `root` / your root password. For volume snapshots, set `platform.storage.snapshotClass` (e.g. `longhorn`) — see [Configuration — Snapshots](https://virtfoundry.github.io/helm-charts/docs/guide/configuration/#snapshots-vm-vs-volume).

## Repositories

| Repository | Purpose |
|------------|---------|
| [virtfoundry/core](https://github.com/virtfoundry/core) | REST API, UI (this repo) |
| [virtfoundry/operator](https://github.com/virtfoundry/operator) | `virtfoundry.io` CRDs and Kubernetes operator |
| [virtfoundry/vks](https://github.com/virtfoundry/vks) | VKS operator: `VKSCluster` to Kamaji control plane and worker Instances |
| [virtfoundry/vks-image-factory](https://github.com/virtfoundry/vks-image-factory) | Node images (KubeVirt containerDisk) for VKS workers |
| [virtfoundry/helm-charts](https://github.com/virtfoundry/helm-charts) | Helm charts, docs, deploy scripts |
| [virtfoundry/terraform-provider-virtfoundry](https://github.com/virtfoundry/terraform-provider-virtfoundry) | Terraform provider |

## Project and commercial offerings

Everything in the [`virtfoundry`](https://github.com/virtfoundry) GitHub organization is Apache 2.0 and is the complete product: no core feature is held back for a paid edition. Project decisions follow [GOVERNANCE.md](GOVERNANCE.md).

Separately, **Thurler IT** (owned by the lead maintainer) sells services and add-ons around VirtFoundry: migration from CloudStack/VMware, SSO, billing and SLA support ([thurlerit.com](https://thurlerit.com)). That code lives outside this organization and uses only the public API and CRDs. Details: [docs/PRODUCT.md](docs/PRODUCT.md).

## Development

**Production / homelab:** `store.driver=kubernetes` — platform state in `virtfoundry.io` CRDs.

**Local without cluster:** memory store (default for `go run`).

**Prerequisites for kubernetes store:** [Platform prerequisites](https://virtfoundry.github.io/helm-charts/docs/guide/prerequisites/) — KubeVirt, Multus, CDI, operator CRDs.

```bash
export VIRTFOUNDRY_STORE=kubernetes
ROOT_PASSWORD=virtfoundry go run ./cmd/server
cd ui && npm install && npm run dev
```

Requires `KUBECONFIG` pointing at a cluster with `virtfoundry.io` CRDs installed.

See [docs/superpowers/specs/2026-09-01-crd-operator-design.md](docs/superpowers/specs/2026-09-01-crd-operator-design.md) and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

**gRPC spike (experimental):** `InstanceService` behind cmux on the same `:8080` as REST — see [docs/GRPC-SPIKE.md](docs/GRPC-SPIKE.md). REST remains canonical for UI/TF; disabled by default; set `VIRTFOUNDRY_GRPC=1` to enable.

## Documentation

| Doc | Description |
|-----|-------------|
| [docs/CI.md](docs/CI.md) | Required PR checks (Go, UI, Helm, Terraform) |
| [docs/WHY.md](docs/WHY.md) | Positioning vs Proxmox / KubeVirt / Harvester |
| [ROADMAP.md](ROADMAP.md) | Near-term product themes |
| [docs/GRPC-SPIKE.md](docs/GRPC-SPIKE.md) | Experimental gRPC InstanceService + cmux (:8080) |
| [docs/CNCF-CHECKLIST.md](docs/CNCF-CHECKLIST.md) | Traction & CNCF Sandbox checklist |
| [docs/CNCF-SANDBOX-APPLICATION.md](docs/CNCF-SANDBOX-APPLICATION.md) | Sandbox application draft (tracked in [#200](https://github.com/virtfoundry/core/issues/200)) |
| [GOVERNANCE.md](GOVERNANCE.md) | How decisions are made |
| [MAINTAINERS.md](MAINTAINERS.md) | Lead (Matheus) and maintainers (Weslei, Rodrigo) |
| [ADOPTERS.md](ADOPTERS.md) | Who runs VirtFoundry |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | System design and API overview |
| [docs/VM-TEMPLATES.md](docs/VM-TEMPLATES.md) | VM template catalog, ISO import, container disks |
| [docs/PRODUCT.md](docs/PRODUCT.md) | Product model (core vs enterprise) |

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Security: [SECURITY.md](SECURITY.md). Conduct: [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md). Maintainers: [MAINTAINERS.md](MAINTAINERS.md).

Questions and ideas: [GitHub Discussions](https://github.com/virtfoundry/core/discussions). Traction board: [VirtFoundry Traction](https://github.com/orgs/virtfoundry/projects/1).

## License

Apache License 2.0 — see [LICENSE](LICENSE) and [NOTICE](NOTICE).