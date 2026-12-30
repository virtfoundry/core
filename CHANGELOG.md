# Changelog

All notable changes to **VirtFoundry** (API, UI) are documented here.

Format based on [Keep a Changelog](https://keepachangelog.com/). Versioning: [SemVer](https://github.com/virtfoundry/helm-charts/blob/main/docs/project/versioning.md).

## [Unreleased]

### Added

- **Resource tags (API + UI):** `VPC`, `SecurityGroup`, `VKSCluster`, IAM (`User`, `Role`, `APIKey`), `Network`, `Volume`, `Snapshot`, `VMSnapshot` and `SSHKeyPair` now carry a `tags` list, mirroring the existing VM `Instance.spec.tags`. Create endpoints accept `tags` (`POST /vpcs`, `/security-groups`, `/vks/clusters`, `/users`, `/roles`, `/api-keys`, `/networks`, `/volumes`, `/snapshots`, `/vm-snapshots`, `/ssh-keys`, `/ssh-keys/register`). New tag-only `PATCH` endpoints were added (`/vks/clusters/{name}`, `/api-keys/{id}`, `/volumes/{id}`, `/snapshots/{id}`, `/vm-snapshots/{id}`, `/ssh-keys/{id}`) and the existing `PATCH /vpcs/{id}`, `/security-groups/{id}`, `/users/{id}`, `/roles/{id}` and `/networks/{id}` now also accept `tags` while keeping every other field optional. Tags are normalized server-side (trim, drop blanks, dedupe) and persisted on each CR's `spec.tags`. The UI adds a reusable `TagsInput` / `TagPills` / `TagsEditorModal` and a Tags column with an "Edit tags" action on the VPCs, Security Groups, Clusters, IAM, Networks (incl. public network), Volumes, Snapshots, VM Snapshots and SSH Keys pages.
- **Load balancers in the console:** a list with the target groups, a page that shows the path from the public IP to each VM, and a form that creates the load balancer, its port and its VM group in one step ([#252](https://github.com/virtfoundry/core/issues/252)). The page warns when a VM is on a tenant network, because connections from outside may not reach it ([#299](https://github.com/virtfoundry/core/issues/299)), and when a registered VM changed its IP.
- `GET /load-balancers` returns `listeners` and `GET /target-groups` returns `targets`. `DELETE /target-groups/{id}/targets/{target_id}` removes a VM from a group.
- **Network map in the console:** private subnets by node. Pick a VM to see which VMs of its subnet it can talk to; a private subnet does not cross nodes ([#299](https://github.com/virtfoundry/core/issues/299)).
- **Nodes page (root only)** and `GET /nodes`: CPU, memory and pod slots reserved on each node, how many VMs run there, why a node takes no new VMs, and how many VMs of each offering still fit. Read only; it uses permissions the chart already grants.
- `host_name` of a VM is filled with the Kubernetes store, from `Instance.status.nodeName`. It was always empty there. VM events carry it too. Needs the operator release that writes the field and its CRD; without them it stays empty and the network map says so.

### Fixed

- The console shows the dark theme logo when the theme follows the system, which is the default. It showed the light theme logo, grey on a dark background.
- With the Kubernetes store, reads made at the same time no longer wait for each other. The API limited itself to 5 calls per second to the cluster, so a console page could take several seconds. The limit is now 50, with bursts of 100.
- **Security:** `DELETE /api-keys/{id}` now revokes the key. With the Kubernetes store it answered 204 and the key kept working. Keys revoked before are still listed and still valid: revoke them again.
- **Security:** `POST /tenants` answers 409 when the slug, or a user named `<slug>-admin`, already exists. It answered 201 and replaced the password of that user. A creation that failed half way, with no admin user yet, can be repeated.
- With the Kubernetes store, a create, update or delete that the cluster refuses now returns an error. The API answered 200, 201 or 204 for objects that were never stored, changed or deleted. The error says which object failed; the cluster detail is in the API log. A PVC or snapshot created for a record that could not be stored is removed.
- `POST /vms` answers 409 when the tenant already has a VM with that name, or one still being deleted. It answered 201 and changed the existing VM. This applies to the Kubernetes store.
- Creating an API key with the name of an existing key of the same tenant answers 409; a key without a name is called `default`. It answered 201 and neither key worked. The name is free again after a revoke.
- The NetworkPolicy of a new security group uses the ID the API returns. It used a temporary ID, so the policy matched no VM until the group was edited, and stayed behind when the group was deleted. Edit a group created before to get its policy, and delete the leftover `sg-*` policies by hand.
- **Security:** the SSH NodePort of a VM (`POST /vms/{name}/ssh`) follows the VM. It kept the IP the VM had when SSH was exposed, so after a stop and start it could stop working or reach another VM that got the old IP. The API now points it to the current IP within seconds, to nothing while the VM is stopped. The `Instance` owns the Service, so Kubernetes removes it when the VM is deleted, also with `kubectl`. Stale NodePorts of existing VMs are repaired on upgrade. Those of VMs deleted before stay until removed by hand (`kubectl get svc -A -l virtfoundry.io/vm-ssh`); a new VM with the same name does not inherit the exposure.
- With the operator, the API no longer decides where the SSH NodePort of a VM goes: the operator does, through a relay, so the port answers on every node ([core#299](https://github.com/virtfoundry/core/issues/299)). The API still creates the port and removes the `Endpoints` it wrote before. **Upgrade the operator and its chart first:** with an older operator, exposed ports stop answering. Ports do not change.
- Removing every rule from a security group is now stored. The API answered with the old rules, and the next edit of the group applied them again.
- Custom tenant roles work with the Kubernetes store. They were stored without permissions, could not be edited, deleted or assigned, and a user given one got read-only access instead. Custom roles created before have no permissions: set them again. Users that were given one have an empty role reference and keep read-only access: assign the role again.
- A custom role grants exactly the permissions it lists. An empty or deleted role grants nothing; it used to fall back to read-only access.
- Assigning a role requires holding every permission it grants, by ID, by name or by default. Before, `users:write` alone was enough to hand out `tenant.admin`. A refused IAM request answers 403 instead of 500.
- Role names must have only lowercase letters, digits and `-` (up to 63 characters), and names that match a system role are refused. Other names answered 201 without storing the role.
- With more than one API replica, a replica with an outdated tenant cache could return `400 tenant_id required for root` and remove the tenant link from the root user. A tenant missing from the cache is now reloaded, a user save keeps the existing tenant link when the tenant cannot be resolved, and a replica that loses the race to create a tenant uses the stored record.
- With the Kubernetes store, VM reads no longer use the 20s in-process list cache, so a change made by the operator or another API replica shows on the next request. Catalog lookups now run once per distinct offering and template in a list.
- With the Kubernetes store, `GET /vms` and `GET /vms/{name}` return the VM networks in `nics`, with `network_id`. They were missing after the deploy answer. `ip` is filled when the VM has one network. The console shows the network of each VM and the VM count of each network.
- `POST /load-balancers` and `POST /target-groups` answer 409 when the name is taken, and `POST /load-balancers/{id}/listeners` answers 409 when the port is already open. Registering a VM that is already in a target group updates its IP; it added a second target. A load balancer name the operator cannot use (no letter or digit, or more than 60 characters) answers 400. `DELETE /target-groups/{id}` answers 409 while a port uses the group. When the load balancers or target groups cannot be read, the lists answer with an error instead of an empty list.
- `DELETE /networks/{id}` and `DELETE /vpcs/{id}` answer 409 while a VM uses the network. With the Kubernetes store the check never matched, so the network was removed from under the VM. When the VMs cannot be read, the request fails and the network stays.
- The API starts faster with a public network. It wrote every address of the IP pool again on each start, two calls per address, which took 38 seconds for 90 addresses. A larger pool could exceed the liveness probe and restart the pod in a loop. It now writes only the missing addresses.

### Changed

- **Security:** with operator reconcile (the default with the Kubernetes store), `POST /vms` answers 400 when `security_group_ids` is not empty (with `async: true`, the job fails). The field was dropped without a warning, so the VM ran without the rules the caller asked for. Security groups are not enforced on VM networks yet: they are NetworkPolicies, which do not filter the Multus bridge a VM is attached to ([#293](https://github.com/virtfoundry/core/issues/293)). Remove the field from API calls. VMs that already exist keep running. In Terraform, provider 0.4.1 and older destroys and recreates a VM when the attribute is removed: upgrade the provider first, or leave the attribute on existing VMs.
- Load balancers, listeners, target groups and targets are stored as `LoadBalancer` and `TargetGroup` CRs, so they survive API restarts. The operator creates the Service and EndpointSlices. Needs operator#85 and its CRDs. Load balancers created on 0.13 were held in API memory and must be created again; a new one with the same name takes over the existing Service.
- Root impersonation audit records are written to stdout as JSON with `audit=true`, whatever the configured log level. They were kept only in API memory, with no endpoint to read them and no size limit. Collect them from the API pod logs.
- With the Kubernetes store, the API no longer creates tenant namespaces, quotas or the CDI egress policy: it writes the Tenant CR and waits up to 60s for `virtfoundry-operator` to create the namespace. New tenants get only the operator quota (20 PVCs instead of 50, plus its CPU, memory and Service limits). Quotas the API created before stay until removed by hand. Needs an operator with the CDI egress policy (operator#84).
- gRPC spike (cmux on `:8080`) is now disabled by default; set `VIRTFOUNDRY_GRPC=1` to enable.

## [0.13.0] - 2026-11-13

### Fixed

- Isolated networks of different tenants no longer share a bridge: each tenant gets its own bridge (`vfb` + 8 hex of the namespace hash) and its own CNI network name, and core refuses a VPC CIDR that overlaps any other tenant's VPC. Before, a VM in one tenant could reach a VM of another tenant on the same node ([#272](https://github.com/virtfoundry/core/pull/272)).
- Deploying with an unknown `service_offering_id` returns 400 instead of silently using 1 vCPU / 1024 Mi.
- `SaveVM` returns the error: a failed Instance write no longer answers 201 for a VM that exists only in the cache.
- Creating a VPC whose name already exists in the tenant returns 409 instead of overwriting it ([#273](https://github.com/virtfoundry/core/pull/273)).

### Changed

- Version aligned with the VirtFoundry 0.13.0 release.

## [0.12.0] - 2026-10-16

### Added

- **UI:** redesigned console. New shell (grouped sidebar, topbar with tenant switcher, `Ctrl/Cmd+K` command palette, PT/EN switch, light and dark theme), shared tables and pill tabs, and every page and the deploy wizard rebuilt on the new design. Blocks the API cannot fill yet (CPU chart, quotas, events, public IP table) stay hidden ([#259](https://github.com/virtfoundry/core/pull/259)).
- **UI:** dashboard **Cluster overview** (host usage bars, CRD addons strip) ([#261](https://github.com/virtfoundry/core/pull/261)). Needs the two read-only RBAC rules shipped in the API ClusterRole of chart 0.12.0.
- **UI:** VM tags on the redesigned console (list, detail, deploy wizard), stored in `spec.tags` of the Instance ([#260](https://github.com/virtfoundry/core/pull/260)).
- **UI:** the login page shows the remaining attempts and a lockout countdown ([#258](https://github.com/virtfoundry/core/pull/258)).

### Changed

- Dependabot no longer opens npm major-version PRs for `ui` ([#257](https://github.com/virtfoundry/core/pull/257)).
- Docs: VKS moved out of the CNCF Sandbox application scope ([#254](https://github.com/virtfoundry/core/pull/254)).

### Added

- **Dashboard:** the `/dashboard` page now surfaces Kubernetes host telemetry (node count, ready nodes, allocatable CPU and memory, distinct kubelet versions and OS image) sourced from `core/v1/nodes` via the `KubeVirtDriver`. The new `GET /api/v1/dashboard/summary` field `hosts` is additive; older clients keep working. The section renders a disabled state when the cluster is unreachable (Forbidden, RBAC, no kubeconfig) so the endpoint never 500s. Tier 1 only — no new dependency.

### Changed

- **UI:** the dashboard host section is now titled "Cluster nodes" (was "Cluster host"), and the OS label is "OS image" / "Imagem do SO" (was "OS" / "SO"). The data is `Node.Status.NodeInfo.OSImage` from `core/v1/nodes` — i.e. the OS of the cluster nodes that run the workloads, **not** the OS of the developer's machine. In `kind` the value is the kind node image (Debian trixie); in kubeadm on bare metal it is the host OS (e.g. AlmaLinux); in AKS/EKS it is the managed node image (Ubuntu / Amazon Linux). No backend changes, no contract change.
- **UI:** dashboard capacity labels now read "Allocatable CPU (cluster)" / "Allocatable memory (cluster)" (PT: "CPU alocável (cluster)" / "Memória alocável (cluster)"). The values are the **sum of `Status.Allocatable` across all nodes** — they grow with the node count, not with a single host.

### Changed

- **UI:** the "(cluster)" suffix on the CPU and Memory capacity labels was making the cards overflow and break into a second line when the sidebar is expanded. Reverted the labels to "Allocatable CPU" / "Allocatable memory" and moved the aggregation hint to a `title` tooltip on the card. The section title "Cluster nodes" already conveys the scope.
- **UI:** the "Ready nodes" card now shows a small status badge in the top-right corner that summarises cluster node health at a glance: green "All ready" when every node is Ready, yellow "N degraded" when some are not, red "None ready" when zero are. The badge reuses the same colour tokens as the dashboard "Health" card. No new card, no new data — it just lifts `nodes` / `nodes_ready` from the existing payload.

### Added

- **Dashboard:** the stats row now includes a **Storage** card that aggregates tenant-scoped PVCs: `bound / total` (auto-scaled to B/KiB/MiB/GiB/TiB), the percentage of allocated capacity, and the PVC count. New `GET /api/v1/dashboard/summary` field `storage` (additive). Both figures are `spec.resources.requests.storage` sums — allocated capacity, never real guest consumption. Backend reuses the existing PVC list path in `KubeVirtDriver`; empty store, memory mode, and Forbidden degrade gracefully.

### Added

- **Dashboard:** the Cluster nodes section now includes a **Cluster addons** strip with one coloured dot per critical dependency: KubeVirt, CDI, Multus, metrics-server, networking. Statuses: green (installed and reachable), grey (absent — CRD/API not registered), yellow (unreachable — Forbidden or transient failure). New `GET /api/v1/dashboard/summary` field `addons` (additive) with a 30s in-memory cache. The probe lists CRDs metadata-only (`PartialObjectMetadataList` Accept header) with a 4s call timeout, and derives the API group from the CRD object name — the full OpenAPI schemas never cross the wire. Discovery calls are not AST-scanned by `rbac_contract_test.go`; the required `apiextensions.k8s.io/customresourcedefinitions` get/list grant is listed under `dynamicClient` in `docs/rbac-contract.yaml` for the chart. Memory mode and nil client render every dot as yellow.

### Changed

- **API:** the addons probe is now **dynamic** — `KubeVirtDriver.probeAddons` lists every `CustomResourceDefinition` and groups by the `app.kubernetes.io/name` label (the standard Helm/Kustomize convention). The hard-coded list (kubevirt, cdi, multus, metrics-server, networking, cert-manager) is gone; any chart that follows the convention appears automatically. Because the list is fetched metadata-only, the `Established` condition is no longer observable — status is `ok` by presence. CRDs without the label are ignored. The UI keeps the i18n map for the well-known names and falls back to the raw `app.kubernetes.io/name` value for everything else.

### Changed

- **API:** `probeAddons` now resolves the addon name through three Helm labels (`app.kubernetes.io/name`, then `part-of`, then `component`) and falls back to a substring match against a small alias table (`kubevirt.io` → `kubevirt`, `cdi.kubevirt.io` → `cdi`, `k8s.cni.cncf.io` → `multus`, `cert-manager.io` → `cert-manager`, `istio.io` → `istio`, `monitoring.coreos.com` → `prometheus`, `tekton.dev` → `tekton`, `argoproj.io` → `argocd`). Add-ons installed without Helm labels still surface, and a CRD whose group has no alias is silently skipped (no false positives).

### Changed

- **Security:** the dashboard **Cluster overview** section (nodes, ready, CPU/memory capacity and usage, addons strip) is now visible to **root only**. The handler passes `actor.Role` to the service, the service omits the `hosts`, `storage` and `addons` fields from `DashboardSummary` for any non-root actor, and the React side hides the card when `selectIsRoot` is false. Tenant admins and tenant users keep the rest of the dashboard (volumes, VPCs, SGs, networks, recent VMs, health badge) but the platform-wide telemetry is gone — both from the rendered page and from the JSON response.

### Added (backend — UI integration pending)

- **API:** `GET /api/v1/dashboard/summary` now includes a new optional `hosts.usage` field with cluster-wide `cpu_usage_millicores` and `memory_usage_bytes` aggregated from `metrics.k8s.io/v1beta1/nodes` (served by `metrics-server`). Backend reads via the discovery REST client, caches the result for 30s, and tolerates the API being absent (404), Forbidden (403), or transiently unavailable (5xx, timeout) — the field is omitted and the dashboard renders a degraded state. The chart still has to grant `metrics.k8s.io/nodes` get/list in the API ClusterRole (entry listed under `dynamicClient` in `docs/rbac-contract.yaml`); `metrics-server` is a documented prerequisite. The UI is unchanged in this slice; Tier 1 cards keep their current look.

### Added (UI — Tier 2 cards)

- **UI:** the Cluster nodes section now renders usage bars in the CPU and Memory cards whenever the backend reports `hosts.usage`. Each bar shows `used / allocatable` and a percentage with a colour ramp: `< 60%` primary, `60–85%` warning, `≥ 85%` error. When `metrics-server` is absent the cards show "metrics-server unavailable" / "metrics-server indisponível" instead of the bar — the endpoint still answers, the dashboard stays usable. PT/EN i18n parity checked by `i18n.test.ts`.

## [0.11.3] - 2026-10-07

### Fixed

- **VKS:** creating a cluster with `network_ref` set to the network display name (for example `default`) made the worker Instances fail with `network "default" not found`. The API now resolves the name to the Network CR (`default-default`); an unknown or ambiguous name returns 400 ([#249](https://github.com/virtfoundry/core/issues/249)).
- **UI proxy:** the bundled nginx kept the port out of the `Host` header, so the console WebSocket failed the origin check (403) when the UI was served on a non-default port ([#246](https://github.com/virtfoundry/core/pull/246)).

### Added

- `GET /api/v1/healthz` (and `/health`) for load balancer and install checks ([#248](https://github.com/virtfoundry/core/pull/248)).

## [0.11.2] - 2026-10-07

### Fixed

- **UI:** the login page showed made-up figures (99.9% SLA, 10K+ managed VMs, 24/7 support). It now shows verifiable facts: Apache 2.0, KubeVirt, CRDs ([#239](https://github.com/virtfoundry/core/issues/239)).
- **UI:** the four "Copy ssh" buttons (deploy wizard, VM detail, VM list) did nothing on a page served over plain HTTP, because `navigator.clipboard` does not exist there. They use the clipboard fallback and show Copied only when the copy worked ([#242](https://github.com/virtfoundry/core/issues/242)).

## [0.11.1] - 2026-10-07

### Fixed

- **API:** a deploy without `template_id` under operator reconcile answers `400` instead of `201` followed by a failed Instance ([#229](https://github.com/virtfoundry/core/issues/229)).
- **API:** the VM snapshot list keeps `phase` and `vm_name`; the CR round-trip no longer blanks them ([#230](https://github.com/virtfoundry/core/issues/230)).
- **API:** the SSH key fingerprint is derived from the public key when the CR has none, also for existing keys ([#231](https://github.com/virtfoundry/core/issues/231)).
- **UI:** the deploy wizard shows a loading line instead of "no templates" while the catalog loads ([#226](https://github.com/virtfoundry/core/issues/226)).
- **UI:** status badges, the wizard review (Offering, Deploy, GPU / host-device) and the PT `vks.form.offering` are translated; a test checks pt/en key parity ([#227](https://github.com/virtfoundry/core/issues/227)).

### Changed

- Dependency updates: Go modules (gRPC 1.84, zap, viper, x/crypto, KubeVirt client 1.9; the k8s libraries stay on the minor the KubeVirt client is built against), Docker base images, GitHub Actions. CI uses the Go version from `go.mod`.
- Dependabot groups only minor and patch npm updates (majors arrive as separate PRs) and ignores minor/major bumps of single `k8s.io/*` libraries.

## [0.11.0] - 2026-10-07

### Changed

- Version alignment with operator, vks and the charts. No code changes since 0.10.0. **The CRDs now come from the `virtfoundry-crds` chart**, so install it before core: see [CRDs and upgrades](https://virtfoundry.github.io/helm-charts/docs/guide/crds/).

## [0.10.0] - 2026-10-06

### Added

- **VKS (Kubernetes clusters)** — gRPC `ClusterService` on cmux `:8080` with a thin REST shim; `GetClusterSummary` for the guest cluster; console create form driven by the version/template catalog, cluster detail page, worker VMs on the Nodes tab, Workloads tab; control plane defaults to `LoadBalancer`.
- **Node image** — `ghcr.io/virtfoundry/` containerDisk images pass the allowlist; seeded `ubuntu-node-1-36-5` template (digest-pinned).

### Security

- Container images signed with cosign keyless on release.
- CodeQL, Scorecard, Dependabot (grouped monthly) and dependency review.
- RBAC contract test for the API's typed Kubernetes calls.

### Fixed

- Tenant namespaces get the operator ownership labels; backfill touches only those labels, never crashes the API when forbidden, and finds legacy Tenant CRs by `spec.slug`.
- Root credential Secret is recovered on server start.
- Seeded node template pinned to the working containerDisk digest.

### Changed

- CNCF readiness docs and supply-chain checklist updated.

## [0.9.0] - 2026-10-01

### Added

- **Realtime / gRPC** — Instance CR informer publishes full VM events; `WatchInstances` stream; UI consumes WS `power_state` for Start/Stop; poll backs off when websocket healthy; query invalidation beyond `vm.*`.
- **CRD-first compute** — isolated Multus networks on deploy; `ssh_key_id` → Instance `sshKeyRefs`; wizard cloud-init persisted; single actuator under `operatorReconcile`.
- **gRPC spike** — `InstanceService` behind cmux on `:8080`.
- **UI** — deploy wizard network cards/auto-pick, post-deploy IP/SSH/console CTAs, actions menu / template cards / tenant switcher, onboarding network step, OverflowMenu portal fix, clipboard `execCommand` fallback for one-time secrets (Weslei).

### Security

- SSH private PEM treated as one-time secret (names-only thereafter).
- CORS OPTIONS preflight on mux method-mismatch routes.
- HTTP timeouts, body limits, log tail caps.
- ContainerDisk image allowlist on deploy; events/console ticket hardening; autopermission fail-open closed.
- Platform-owned label stamped on Offerings (coordinates operator dedicatedCPU gate).

### Fixed

- Cold-path latency on `/api-keys` / snapshots (N+1 hydration, scoped lists, JWT user by username).
- Unique Network CR names per VPC; refuse delete of default VPC subnet.
- Honest List/Sync under `operatorReconcile`; CI digest write-back auth.

## [0.8.0] - 2026-09-28

### Added

- **UI day-2 polish** — deploy wizard em steps (compute → disco → rede → acesso → review), feedback de progresso no deploy, pré-checagens, Activity/Retry em Error, filtros por estado, confirm delete com digitar nome.
- **Operação na lista/detalhe** — ⌘K (command palette), clone (“Deploy like this”), bulk start/stop/delete, tags/pin/favorites (local), split view, gallery de templates, SSH one-liner, rename de display name sem Stopped, error catalog, onboarding checklist no dashboard, banner de impersonate (root), export CSV, tema “seguir sistema”.
- **Cloud-init editor local** na VM (validação YAML leve + secrets mascarados; não aplica no guest sem API).

### Fixed

- Select de chave SSH no wizard não mostra `()` quando `fingerprint` vem vazio.

## [0.7.3] - 2026-09-25

### Fixed

- **VM deploy shows Error / 0 vCPU after operator 0.7.2** — Instance CRs written by the API for pod-network (or CR-first without Multus `spec.nics`) now set `virtfoundry.io/allow-pod-network=true`, matching the operator opt-in. `ListVMs` / `SyncAllVMStates` enrich CPU/memory/template from Offering/Template refs so the UI no longer shows `0 vCPU / 0 MiB` when the Instance status has no sizing fields (background sync no longer overwrites the list cache without enrichment).

## [0.7.2] - 2026-09-25

Security release: cumulative product-security audit fixes since 0.7.1 (SSH defaults, console tickets, JWT/root secrets, CORS/WS Origin, ISO allowlist, CDI importer egress, non-root images, http(s) template→ISO).

### Security (BREAKING)

- **Do not default Linux guest SSH password to `ubuntu`** (issue [#97](https://github.com/virtfoundry/core/issues/97))
  - `BuildLinuxUserData` no longer invents `password: ubuntu` with `ssh_pwauth: true` and NOPASSWD sudo when no SSH keys are provided. Linux cloud-init requires an SSH public key **or** an explicit one-time password; otherwise create fails with a clear `400`.
  - Password SSH (`ssh_pwauth`) is enabled only when `cloud_init_password` is supplied on deploy (or an explicit `vm.default_password` / `VIRTFOUNDRY_VM_DEFAULT_PASSWORD` is configured for seed templates). SSH-key-only deploys keep `ssh_pwauth: false` and `lock_passwd: true`.
  - Seeded `ubuntu-2204` templates no longer bake a published default password. On startup, catalog seed strips historical `password: ubuntu` user-data from that template.
  - UI: SSH key is required for Linux VM create. API: optional `cloud_init_password` for lab/automation paths that cannot use keys.
  - Deploys that supply an SSH key or one-time password use the hypervisor cloud-init path (Instance CR does not yet carry `sshKeyRefs`).

### Security

- **UI/API images run non-root** (coordinates [helm-charts#42](https://github.com/virtfoundry/helm-charts/issues/42))
  - UI nginx listens on **8080** (was 80) with an unprivileged main config and `USER nginx`. Helm Service stays `80→8080`.
  - API image runs as UID `65532` (`nonroot`). Chart pod `securityContext` must match.
- **CDI importer egress NetworkPolicy in each tenant namespace** (follow-up to [#95](https://github.com/virtfoundry/core/issues/95) / [helm-charts#49](https://github.com/virtfoundry/helm-charts/issues/49))
  - `EnsureTenantNamespace` creates/updates `virtfoundry-cdi-importer-egress`, selecting CDI pods labeled `cdi.kubevirt.io=importer`. DNS to kube-dns/CoreDNS is allowed; egress to `0.0.0.0/0` and `::/0` excludes private / link-local / CGNAT ranges so DNS rebinding of an allowlisted ISO host cannot reach cluster-internal or metadata addresses over the pod network.
  - Existing tenants pick up the policy on API bootstrap (`EnsureTenant` / `BootstrapDefaultSecurityGroups`) without recreating the tenant record.
  - Docs: [VM-TEMPLATES.md](docs/VM-TEMPLATES.md#cdi-importer-egress-networkpolicy). Chart docs and operator notes live in helm-charts.

### Security (BREAKING)

- **VNC console requires `vms:console` and no longer accepts a JWT in the URL** (issue [#94](https://github.com/virtfoundry/core/issues/94))
  - `/ws/console` is mounted behind `RequirePermission(vms:console)`. A tenant viewer holding only `vms:read` can no longer open an interactive console; `tenant.operator` and `tenant.admin` still can. Cross-tenant access is unchanged — the VM is resolved inside the caller's own tenant.
  - New `POST /api/v1/vms/{name}/console-ticket` returns a single-use ticket that expires in 30 seconds and is bound to one VM and tenant. The browser opens `wss://…/ws/console?ticket=…`, so a long-lived JWT never reaches access logs, reverse-proxy logs or browser history. The endpoint is authorized on `vms:console` alone, so a custom role can grant console access without `vms:write`.
  - Credentials are read from headers only (`Authorization`, `X-API-Key`). The previous `?token=` fallback is gone from the REST API and from `/ws/console`. It remains on `/ws/events`, which has no ticket handshake and where a browser cannot set headers.
  - Clients that relied on `?token=` for REST calls or for the console must move to the `Authorization` header or to the ticket handshake.

- **Refuse to start with default `JWT_SECRET` or `ROOT_PASSWORD`** (issue [#93](https://github.com/virtfoundry/core/issues/93))
  - `JWT_SECRET` must be provided via env / Kubernetes Secret: empty, shorter than 32 characters, or equal to the historical defaults (`change-me-in-production`, `dev-secret-change-in-prod`) cause the server to exit non-zero with a clear error.
  - `ROOT_PASSWORD` is enforced only when set via env / Kubernetes Secret: at least 12 characters and not the historical default `virtfoundry` (case-insensitive).
  - An **empty** `ROOT_PASSWORD` is accepted. On a brand-new install with no root user in the store, the server generates a strong one-time password, bootstraps the root user with it, and logs it once at startup as a `WARN` — capture it from the boot log; it is not persisted in plaintext. On subsequent boots with the same empty env, the existing root hash is kept (no rotation).
  - Dev-only escape hatch: `VF_ALLOW_INSECURE_DEFAULTS=1` opts out of both checks (prints a `WARN` at startup). Never use this in production. Not exposed via the YAML config file.
  - `docker/Dockerfile` no longer bakes `config/config.yaml.example` into the image; the Helm chart (`virtfoundry/helm-charts`) must mount or render the config (tracked separately).
  - MINOR bump for 0.x per [RELEASES.md](./RELEASES.md).

### Security

- **Restrict CORS and pin console WebSocket Origin** (issue [#98](https://github.com/virtfoundry/core/issues/98))
  - API CORS no longer emits `Access-Control-Allow-Origin: *`. Responses reflect only the request host (same-origin UI proxy) or an origin listed in `security.allowed_origins` / `VIRTFOUNDRY_ALLOWED_ORIGINS`. Cross-origin preflight from a disallowed origin is `403`.
  - `/ws/console` overrides the KubeVirt upgrader's allow-all `CheckOrigin` with the same allowlist already used by `/ws/events` (ticket auth from [#94](https://github.com/virtfoundry/core/issues/94) / [#111](https://github.com/virtfoundry/core/pull/111) made this safe).
  - UI nginx (`docker/nginx-ui.conf`) adds `Content-Security-Policy: frame-ancestors 'self'`, `X-Content-Type-Options: nosniff`, and `Referrer-Policy: strict-origin-when-cross-origin` without changing `/api/` or `/ws/` proxy behaviour.

- **Allowlist ISO HTTP import URLs** (issue [#95](https://github.com/virtfoundry/core/issues/95))
  - A tenant-supplied ISO URL used to become `spec.source.http.url` verbatim, so `vms:write` was enough to make the in-cluster CDI importer fetch cloud metadata (`169.254.169.254`), in-cluster services (`https://kubernetes.default.svc`), the node, or any RFC1918 host.
  - ISO URLs now require `https` on port 443, must not embed credentials, and may not target loopback, link-local, private/shared/reserved ranges (including their NAT64 re-encoding) or internal names (`*.svc`, `*.local`, `*.internal`, `*.localdomain`, `*.home.arpa`, single labels). Rejected URLs answer `400` and nothing is persisted.
  - The host must also be on an allowlist: `security.iso_import.allowed_hosts` (or `VIRTFOUNDRY_ISO_ALLOWED_HOSTS`), defaulting to the public ISO mirrors and object storage endpoints documented in [docs/VM-TEMPLATES.md](docs/VM-TEMPLATES.md#allowed-iso-urls). `security.iso_import.disable_http_import` (or `VIRTFOUNDRY_ISO_DISABLE_HTTP_IMPORT=1`) refuses URL imports entirely; `iso_volume_id` still works.
  - Defense in depth: `CreateHTTPImportDataVolume` re-checks the target, so no caller can reach CDI with a private or in-cluster URL.

### Changed

- `cmd/server` exits with a clear error on YAML load failure (was: silent fallback to defaults).
- `config/config.yaml.example` documents the env requirement instead of carrying a placeholder `jwt_secret`.
- `config/README.md` local-dev example uses `openssl rand -base64` to mint `JWT_SECRET` / `ROOT_PASSWORD`.

## [0.7.1] - 2026-09-04

### Fixed

- VM create image list hides the platform Windows ISO until the tenant uploads an ISO (CDI import ready)

### Changed

- Full Apache-2.0 `LICENSE` text in the repository
- UI and docs advertise `0.7.1`

### Added

- Draft [`docs/CNCF-SANDBOX-APPLICATION.md`](docs/CNCF-SANDBOX-APPLICATION.md)

## [0.7.0] - 2026-09-02

First tagged release of the CRD-store / operator line (no separate `v0.6.0` tag was ever published).

### Added

- Kubernetes `Repository` store (`virtfoundry.io` CRDs) as the only persistence backend
- [virtfoundry/operator](https://github.com/virtfoundry/operator): `v1alpha1` CRDs, Tenant namespace reconciler, Instance status sync from KubeVirt
- VM list performance improvements (CR fast path, reduced writes on list)

### Removed

- MySQL store (`mysql.go`, migrations, `go-sql-driver/mysql`)
- `cmd/worker` and `cmd/migrate` (CloudStack MySQL import)
- Worker binary from API container image

### Changed

- **Breaking (0.x):** MySQL store, embedded MySQL chart resources, and `cmd/worker` removed
- Store backends: **kubernetes** (production) or **memory** (local dev/tests) only
- Helm chart defaults to CRD store; install **virtfoundry-operator** before API/UI
- Docs: [Platform prerequisites](https://virtfoundry.github.io/helm-charts/docs/guide/prerequisites/) with KubeVirt, Multus, CDI, Longhorn, MetalLB links
- UI and docs advertise `0.7.0`

### Fixed

- Console auth tenant isolation via `resolveVMAccess`
- Homelab validated: API + operator + UI without MySQL/worker pods

## [0.5.0] - 2026-08-16

Pre-1.0 release line (project is **not** SemVer 1.0). Premature `v1.0.0`–`v1.5.0` tags/releases were deleted in the 2026-09-27 version cleanup; their shipped features are recorded here under `0.5.0`. UI/Helm advertise `0.5.0`.

### Added (absorbed from deleted premature 1.x line)

- IAM: users, roles, API keys (`vfd_live_...`), permission middleware, tenant admin bootstrap, `/iam` UI
- Default VPC per tenant; self-service API keys; volumes attach/detach; service offerings CRUD; template catalog + ISO import; root delete-tenant; dedicated CPU offerings; Features guide
- UI: Redux client state, accordion nav, login redesign, version from `package.json`

### Fixed (absorbed)

- Volume delete 409 when attached; VM pod NIC naming; CPU overcommit scheduling; IFNAMSIZ-safe public bridge default; CI attestation fix for containerd 2.x

## [0.2.0] - 2026-08-02

### Added

- VM templates: CRUD API, per-tenant defaults, UI Templates page
- ISO / CDI deploy path for Windows (boot PVC + install ISO)
- Public IP deploy: pool allocation, cloud-init static addressing by MAC
- Security groups: multi-rule editor, default tenant SG bootstrap
- SSH key injection on deploy; public IP requires SG + optional key

### Changed

- Public Multus NAD: macvlan → bridge CNI without IPAM (guest-routable IPs)
- `applyVMInfo`: prefer public NIC IP over pod masquerade address
- VM deploy: dual network (pod + public) when `allowPodNetwork` enabled

### Fixed

- Public VM SSH: cloud-init network-data with correct gateway and IP pool sync
- IP release on VM delete (`ReleaseIPAddressByAddress`)
- UI/API alignment for public network, security groups, and template deploy

## [0.1.0] - 2026-08-01

### Added

- Initial open-source release: multi-tenant IaaS API, worker, React UI
- KubeVirt VM lifecycle, Multus networking, NetworkPolicy security groups
- MySQL persistence, JWT auth, Gateway-compatible deployment

[0.7.3]: https://github.com/virtfoundry/core/compare/v0.7.2...v0.7.3
[0.7.2]: https://github.com/virtfoundry/core/compare/v0.7.1...v0.7.2
[0.7.1]: https://github.com/virtfoundry/core/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/virtfoundry/core/compare/v0.5.0...v0.7.0
[0.5.0]: https://github.com/virtfoundry/core/compare/v0.2.0...v0.5.0
[0.2.0]: https://github.com/virtfoundry/core/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/virtfoundry/core/releases/tag/v0.1.0
