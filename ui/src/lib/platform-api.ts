const API_BASE = import.meta.env.VITE_PLATFORM_API_URL || '/api/v1';

function dispatchUnauthorized() {
  void import('../store').then(({ dispatchUnauthorized: dispatch }) => dispatch());
}

export interface PlatformUser {
  id: string;
  username: string;
  role: 'root' | 'tenant_admin' | 'user';
  tenant_id?: string;
  email?: string;
}

export interface Tenant {
  id: string;
  name: string;
  slug: string;
  namespace: string;
  state: string;
  created_at?: string;
}

export interface PlatformVM {
  id: string;
  name: string;
  display_name?: string;
  namespace: string;
  state: string;
  /** Desired Instance.spec.powerState (Running|Halted). From REST and hub (#176). */
  power_state?: string;
  error_message?: string;
  cpu: number;
  memory_mi: number;
  image?: string;
  template?: string;
  ip?: string;
  hypervisor?: string;
  zone?: string;
  host_name?: string;
  service_offering_id?: string;
  tenant_id?: string;
  tags?: string[];
  nics?: Array<{ name: string; ip?: string; mac?: string; type?: string; network_id?: string; nad_name?: string }>;
  template_ref?: string;
  vpc_id?: string;
  /** SSHKey names injected at deploy (Instance.spec.sshKeyRefs). */
  ssh_key_refs?: string[];
  created_at?: string;
  updated_at?: string;
}

export interface Volume {
  id: string;
  name: string;
  size_gi: number;
  state: string;
  namespace: string;
  pvc_name: string;
  vm_id?: string;
  tags?: string[];
  created_at?: string;
}

export interface VPC {
  id: string;
  name: string;
  cidr: string;
  namespace: string;
  state: string;
  tags?: string[];
}

export interface Network {
  id: string;
  name: string;
  cidr: string;
  vpc_id?: string;
  network_type?: 'isolated' | 'shared';
  gateway?: string;
  nad_namespace?: string;
  nad_name?: string;
  state: string;
  tags?: string[];
  created_at?: string;
}

export interface CIDRBlock {
  cidr: string;
  label: string;
  available: boolean;
  reason?: string;
}

export interface VPCCIDRPlan {
  suggestions: CIDRBlock[];
  existing: string[];
}

export interface SubnetCIDRPlan {
  vpc_cidr: string;
  prefix: number;
  auto?: string;
  suggestions: CIDRBlock[];
  used: string[];
}

export interface SecurityGroup {
  id: string;
  name: string;
  description?: string;
  vpc_id?: string;
  rules: Array<{
    direction: string;
    protocol: string;
    port_from?: number;
    port_to?: number;
    cidr: string;
  }>;
  tags?: string[];
  created_at?: string;
}

export interface LBListener {
  id: string;
  load_balancer_id: string;
  protocol: string;
  port: number;
  /** Empty when the target group no longer exists. */
  target_group_id: string;
}

export interface LoadBalancer {
  id: string;
  name: string;
  description?: string;
  namespace: string;
  service_name: string;
  vip?: string;
  state: string;
  listeners?: LBListener[];
  created_at?: string;
}

export interface LBTarget {
  id: string;
  target_group_id: string;
  vm_id: string;
  ip: string;
  port: number;
}

export interface TargetGroup {
  id: string;
  name: string;
  protocol: string;
  port: number;
  targets?: LBTarget[];
  created_at?: string;
}

export interface Snapshot {
  id: string;
  name: string;
  volume_id: string;
  state: string;
  tags?: string[];
  created_at?: string;
}

export interface VMSnapshot {
  id: string;
  name: string;
  vm_id: string;
  vm_name: string;
  phase: string;
  namespace: string;
  tags?: string[];
  created_at?: string;
}

export interface SSHKeyPair {
  id: string;
  tenant_id: string;
  name: string;
  /** Public OpenSSH authorized_keys line — safe to list/display. */
  public_key: string;
  fingerprint: string;
  tags?: string[];
  created_at?: string;
  // private_key_pem is intentionally absent: only returned once on createSSHKey().
}

export interface VMSSHInfo {
  exposed: boolean;
  node_port?: number;
  vm_ip?: string;
}

function getToken(): string | null {
  return localStorage.getItem('jwt_token');
}

function getTenantId(): string | null {
  return localStorage.getItem('tenant_id');
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly attemptsRemaining?: number,
    readonly retryAfter?: number,
  ) {
    super(message);
  }
}

async function platformFetch<T>(path: string, options: RequestInit = {}): Promise<T> {
  const token = getToken();
  const tenantId = getTenantId();
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...(options.headers as Record<string, string>),
  };
  if (token) headers['Authorization'] = `Bearer ${token}`;
  if (tenantId) headers['X-Tenant-ID'] = tenantId;

  const res = await fetch(`${API_BASE}${path}`, { ...options, headers });
  if (res.status === 401 && !path.startsWith('/auth/login')) {
    dispatchUnauthorized();
    throw new Error('Session expired');
  }
  if (res.status === 429) {
    throw new ApiError(
      '429 Too Many Requests — rate limited',
      undefined,
      Number(res.headers.get('Retry-After')) || undefined,
    );
  }
  const body = await res.json().catch(() => ({}));
  if (!res.ok) {
    const msg = body.error || body.errortext || body.errorText || res.statusText;
    throw new ApiError(msg, body.attempts_remaining, body.retry_after);
  }
  return body as T;
}

export async function login(username: string, password: string) {
  return platformFetch<{ token: string; user: PlatformUser }>('/auth/login', {
    method: 'POST',
    body: JSON.stringify({ username, password }),
  });
}

export async function getMe() {
  return platformFetch<{ id: string; username: string; role: string; tenant_id?: string }>('/auth/me');
}

export async function listTenants() {
  return platformFetch<{ tenants: Tenant[] }>('/tenants');
}

export async function createTenant(data: { name: string; slug: string; admin_password: string }) {
  return platformFetch<{ tenant: Tenant; admin_user?: PlatformUser }>('/tenants', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function deleteTenant(id: string) {
  return platformFetch<{ deleted: boolean; id: string }>(`/tenants/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
}

export async function listVPCs() {
  const res = await platformFetch<{ vpcs: VPC[] | null }>('/vpcs');
  return { vpcs: res.vpcs ?? [] };
}

export async function fetchVPCCIDRPlan() {
  return platformFetch<VPCCIDRPlan>('/vpcs/cidr-plan');
}

export async function fetchNetworkCIDRPlan(vpcId: string, prefix = 24) {
  return platformFetch<SubnetCIDRPlan>(`/networks/cidr-plan?vpc_id=${encodeURIComponent(vpcId)}&prefix=${prefix}`);
}

export async function createVPC(data: { name: string; cidr?: string; tags?: string[] }) {
  return platformFetch<{ vpc: VPC }>('/vpcs', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function updateVPC(id: string, data: { name: string; tags?: string[] }) {
  return platformFetch<{ vpc: VPC }>(`/vpcs/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deleteVPC(id: string) {
  return platformFetch<{ success: boolean }>(`/vpcs/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listVMs() {
  return platformFetch<{ vms: PlatformVM[] }>('/vms');
}

export async function getVM(name: string) {
  return platformFetch<{ vm: PlatformVM; velas_url?: string }>(`/vms/${encodeURIComponent(name)}`);
}

export interface ConsoleTicket {
  ticket: string;
  expires_at: string;
}

/** Single-use, short-lived credential for /ws/console. Requires vms:console. */
export async function createConsoleTicket(name: string) {
  return platformFetch<ConsoleTicket>(`/vms/${encodeURIComponent(name)}/console-ticket`, {
    method: 'POST',
  });
}

/** Short-lived credential for /ws/events — keeps the session JWT out of the URL. */
export async function createEventsTicket() {
  return platformFetch<ConsoleTicket>('/events-ticket', {
    method: 'POST',
  });
}

export async function fetchVMLogs(name: string, tail = 200) {
  const token = localStorage.getItem('jwt_token') || '';
  const tenantId = localStorage.getItem('tenant_id');
  const headers: Record<string, string> = { Authorization: `Bearer ${token}` };
  if (tenantId) headers['X-Tenant-ID'] = tenantId;
  const res = await fetch(`${API_BASE}/vms/${encodeURIComponent(name)}/logs?tail=${tail}`, { headers });
  if (res.status === 401) {
    dispatchUnauthorized();
    throw new Error('Session expired');
  }
  const text = await res.text();
  if (!res.ok) {
    try {
      const body = JSON.parse(text);
      throw new Error(body.error || text);
    } catch {
      throw new Error(text || 'Erro ao carregar logs');
    }
  }
  return text;
}

export async function updateVM(name: string, data: {
  display_name?: string;
  cpu?: number;
  memory_mi?: number;
  service_offering_id?: string;
  tags?: string[];
}) {
  return platformFetch<{ vm: PlatformVM }>(`/vms/${encodeURIComponent(name)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deployVM(data: {
  name: string;
  image?: string;
  template_id?: string;
  service_offering_id?: string;
  cpu?: number;
  memory_mi?: number;
  dedicated_cpu?: boolean;
  network_ids?: string[];
  public_ip?: boolean;
  security_group_ids?: string[];
  ssh_key_id?: string;
  cloud_init_user_data?: string;
  data_volume_id?: string;
  expose_ssh?: boolean;
  display_name?: string;
  tags?: string[];
}) {
  return platformFetch<{ vm: PlatformVM }>('/vms', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function startVM(name: string) {
  return platformFetch('/vms/start', { method: 'POST', body: JSON.stringify({ name }) });
}

export async function stopVM(name: string) {
  return platformFetch('/vms/stop', { method: 'POST', body: JSON.stringify({ name }) });
}

export async function deleteVM(name: string) {
  return platformFetch('/vms/delete', { method: 'POST', body: JSON.stringify({ name }) });
}

export async function listVolumes() {
  return platformFetch<{ volumes: Volume[] }>('/volumes');
}

export async function createVolume(data: { name: string; size_gi: number; tags?: string[] }) {
  return platformFetch<{ volume: Volume }>('/volumes', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function updateVolume(id: string, data: { tags?: string[] }) {
  return platformFetch<{ volume: Volume }>(`/volumes/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deleteVolume(id: string) {
  return platformFetch(`/volumes/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listVMVolumes(vmName: string) {
  return platformFetch<{ volumes: Volume[] }>(`/vms/${encodeURIComponent(vmName)}/volumes`);
}

export async function attachVolumeToVM(vmName: string, volumeId: string) {
  return platformFetch<{ volume: Volume }>(`/vms/${encodeURIComponent(vmName)}/volumes`, {
    method: 'POST',
    body: JSON.stringify({ volume_id: volumeId }),
  });
}

export async function detachVolumeFromVM(vmName: string, volumeId: string) {
  return platformFetch<{ volume: Volume }>(
    `/vms/${encodeURIComponent(vmName)}/volumes/${encodeURIComponent(volumeId)}`,
    { method: 'DELETE' },
  );
}

export async function listNetworks() {
  const res = await platformFetch<{ networks: Network[] | null }>('/networks');
  return { networks: res.networks ?? [] };
}

export async function createNetwork(data: { name: string; cidr?: string; vpc_id: string; prefix?: number; tags?: string[] }) {
  return platformFetch<{ network: Network }>('/networks', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function updateNetwork(id: string, data: { name?: string; tags?: string[] }) {
  return platformFetch<{ network: Network }>(`/networks/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deleteNetwork(id: string) {
  return platformFetch<{ success: boolean }>(`/networks/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listSecurityGroups() {
  const res = await platformFetch<{ security_groups: SecurityGroup[] | null }>('/security-groups');
  return { security_groups: res.security_groups ?? [] };
}

export async function createSecurityGroup(data: {
  name: string;
  description?: string;
  vpc_id?: string;
  rules?: SecurityGroup['rules'];
  tags?: string[];
}) {
  return platformFetch<{ security_group: SecurityGroup }>('/security-groups', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function updateSecurityGroup(id: string, data: {
  name?: string;
  description?: string;
  rules?: SecurityGroup['rules'];
  tags?: string[];
}) {
  return platformFetch<{ security_group: SecurityGroup }>(`/security-groups/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deleteSecurityGroup(id: string) {
  return platformFetch<{ success: boolean }>(`/security-groups/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listLoadBalancers() {
  const res = await platformFetch<{ load_balancers: LoadBalancer[] | null }>('/load-balancers');
  return { load_balancers: res.load_balancers ?? [] };
}

export async function createLoadBalancer(data: { name: string; description?: string }) {
  return platformFetch<{ load_balancer: LoadBalancer }>('/load-balancers', { method: 'POST', body: JSON.stringify(data) });
}

export async function deleteLoadBalancer(id: string) {
  return platformFetch(`/load-balancers/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function createLBListener(lbId: string, data: { port: number; target_group_id: string }) {
  return platformFetch<{ listener: LBListener }>(`/load-balancers/${encodeURIComponent(lbId)}/listeners`, {
    method: 'POST',
    body: JSON.stringify({ protocol: 'tcp', ...data }),
  });
}

export async function deleteLBListener(lbId: string, listenerId: string) {
  return platformFetch(`/load-balancers/${encodeURIComponent(lbId)}/listeners/${encodeURIComponent(listenerId)}`, { method: 'DELETE' });
}

export async function listTargetGroups() {
  const res = await platformFetch<{ target_groups: TargetGroup[] | null }>('/target-groups');
  return { target_groups: res.target_groups ?? [] };
}

export async function createTargetGroup(data: { name: string; port: number }) {
  return platformFetch<{ target_group: TargetGroup }>('/target-groups', {
    method: 'POST',
    body: JSON.stringify({ protocol: 'tcp', ...data }),
  });
}

export async function deleteTargetGroup(id: string) {
  return platformFetch(`/target-groups/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

/** Registering a VM that is already in the group refreshes its IP. */
export async function registerTarget(groupId: string, vmId: string) {
  return platformFetch<{ target: LBTarget }>(`/target-groups/${encodeURIComponent(groupId)}/targets`, {
    method: 'POST',
    body: JSON.stringify({ vm_id: vmId }),
  });
}

export async function deregisterTarget(groupId: string, targetId: string) {
  return platformFetch(`/target-groups/${encodeURIComponent(groupId)}/targets/${encodeURIComponent(targetId)}`, { method: 'DELETE' });
}

export async function listSnapshots() {
  return platformFetch<{ snapshots: Snapshot[] }>('/snapshots');
}

export async function createSnapshot(data: { volume_id: string; name: string; tags?: string[] }) {
  return platformFetch<{ snapshot: Snapshot }>('/snapshots', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function updateSnapshot(id: string, data: { tags?: string[] }) {
  return platformFetch<{ snapshot: Snapshot }>(`/snapshots/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function listVMSnapshots() {
  return platformFetch<{ vm_snapshots: VMSnapshot[] }>('/vm-snapshots');
}

export async function createVMSnapshot(data: { vm_name: string; name: string; tags?: string[] }) {
  return platformFetch<{ vm_snapshot: VMSnapshot }>('/vm-snapshots', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function updateVMSnapshot(id: string, data: { tags?: string[] }) {
  return platformFetch<{ vm_snapshot: VMSnapshot }>(`/vm-snapshots/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deleteVMSnapshot(data: { name: string }) {
  return platformFetch('/vm-snapshots/delete', { method: 'POST', body: JSON.stringify(data) });
}

export async function restoreVMSnapshot(data: { name: string; vm_name: string }) {
  return platformFetch('/vm-snapshots/restore', { method: 'POST', body: JSON.stringify(data) });
}

export async function listSSHKeys() {
  const res = await platformFetch<{ ssh_keys: SSHKeyPair[] | null }>('/ssh-keys');
  return { ssh_keys: res.ssh_keys ?? [] };
}

export async function createSSHKey(data: { name: string; tags?: string[] }) {
  // private_key_pem is one-shot (API key secret pattern); never available on list/get.
  return platformFetch<{ key: SSHKeyPair; private_key_pem: string }>('/ssh-keys', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function registerSSHKey(data: { name: string; public_key: string; tags?: string[] }) {
  return platformFetch<{ key: SSHKeyPair }>('/ssh-keys/register', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function updateSSHKey(id: string, data: { tags?: string[] }) {
  return platformFetch<{ key: SSHKeyPair }>(`/ssh-keys/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deleteSSHKey(id: string) {
  return platformFetch<{ success: boolean }>(`/ssh-keys/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function getVMSSH(name: string) {
  return platformFetch<VMSSHInfo>(`/vms/${encodeURIComponent(name)}/ssh`);
}

export async function exposeVMSSH(name: string, nodePort?: number) {
  return platformFetch<{ node_port: number }>(`/vms/${encodeURIComponent(name)}/ssh`, {
    method: 'POST',
    body: JSON.stringify(nodePort ? { node_port: nodePort } : {}),
  });
}

export interface ServiceOffering {
  id: string;
  name: string;
  display_name: string;
  cpu: number;
  memory_mi: number;
  dedicated_cpu?: boolean;
  state: string;
  storage_tags?: string;
}

export interface VMTemplate {
  id: string;
  tenant_id?: string;
  name: string;
  display_name: string;
  description?: string;
  image: string;
  source_type?: string;
  os_type?: string;
  cloud_init_user_data?: string;
  iso_volume_id?: string;
  iso_size_gi?: number;
  boot_disk_size_gi?: number;
  storage_class?: string;
  import_state?: string;
  hypervisor: string;
  state: string;
  created_at?: string;
}

/** Root only. `reserved` is the sum of pod requests, not usage. */
export interface NodeCapacity {
  name: string;
  cpu_allocatable_millicores: number;
  cpu_reserved_millicores: number;
  memory_allocatable_bytes: number;
  memory_reserved_bytes: number;
  pods_allocatable: number;
  pods: number;
  vms: number;
  cpu_manager: boolean;
  /** Why no new VM lands here; absent when the node accepts them. */
  blocker?: string;
}

export async function listNodes() {
  return platformFetch<{ nodes: NodeCapacity[] }>('/nodes');
}

export async function listServiceOfferings() {
  const res = await platformFetch<{ service_offerings: ServiceOffering[] | null }>('/service-offerings');
  return {
    service_offerings: (res.service_offerings ?? []).filter((o) => o.state === 'Active'),
  };
}

export async function listAllServiceOfferings() {
  const res = await platformFetch<{ service_offerings: ServiceOffering[] | null }>('/service-offerings?include_inactive=true');
  return { service_offerings: res.service_offerings ?? [] };
}

export async function createServiceOffering(data: {
  name: string;
  display_name?: string;
  cpu: number;
  memory_mi: number;
  dedicated_cpu?: boolean;
}) {
  return platformFetch<{ service_offering: ServiceOffering }>('/service-offerings', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function updateServiceOffering(id: string, data: {
  display_name?: string;
  cpu?: number;
  memory_mi?: number;
  state?: string;
  dedicated_cpu?: boolean;
}) {
  return platformFetch<{ service_offering: ServiceOffering }>(`/service-offerings/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deleteServiceOffering(id: string) {
  return platformFetch<{ success: boolean }>(`/service-offerings/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listVMTemplates() {
  const res = await platformFetch<{ vm_templates: VMTemplate[] | null }>('/vm-templates');
  return { vm_templates: res.vm_templates ?? [] };
}

export async function createVMTemplate(data: {
  name: string;
  display_name?: string;
  description?: string;
  image?: string;
  source_type?: string;
  os_type?: string;
  cloud_init_user_data?: string;
  iso_volume_id?: string;
  iso_size_gi?: number;
  boot_disk_size_gi?: number;
  storage_class?: string;
}) {
  return platformFetch<{ vm_template: VMTemplate }>('/vm-templates', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

/** UI allows rename only; other fields are create-time. */
export async function updateVMTemplate(id: string, data: {
  display_name?: string;
}) {
  return platformFetch<{ vm_template: VMTemplate }>(`/vm-templates/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deleteVMTemplate(id: string) {
  return platformFetch<{ success: boolean }>(`/vm-templates/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export interface IAMUser {
  id: string;
  username: string;
  role: string;
  role_id?: string;
  tenant_id?: string;
  email?: string;
  state?: string;
  tags?: string[];
}

export interface IAMRole {
  id: string;
  tenant_id?: string;
  name: string;
  description?: string;
  is_system?: boolean;
  permissions?: string[];
  tags?: string[];
}

export interface IAMAPIKey {
  id: string;
  user_id: string;
  tenant_id?: string;
  name: string;
  prefix: string;
  scopes?: string[];
  tags?: string[];
  expires_at?: string;
  last_used_at?: string;
  revoked_at?: string;
  created_at?: string;
}

export async function listIAMUsers() {
  const res = await platformFetch<{ users: IAMUser[] | null }>('/users');
  return { users: res.users ?? [] };
}

export async function createIAMUser(data: { username: string; password: string; email?: string; role_name?: string; role_id?: string; tags?: string[] }) {
  return platformFetch<{ user: IAMUser }>('/users', { method: 'POST', body: JSON.stringify(data) });
}

export async function updateIAMUser(id: string, data: { email?: string; role_id?: string; state?: string; tags?: string[] }) {
  return platformFetch<{ user: IAMUser }>(`/users/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify(data) });
}

export async function deleteIAMUser(id: string) {
  return platformFetch<void>(`/users/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listIAMRoles() {
  const res = await platformFetch<{ roles: IAMRole[] | null }>('/roles');
  return { roles: res.roles ?? [] };
}

export async function createIAMRole(data: { name: string; description?: string; permissions: string[]; tags?: string[] }) {
  return platformFetch<{ role: IAMRole }>('/roles', { method: 'POST', body: JSON.stringify(data) });
}

export async function updateIAMRole(id: string, data: { description?: string; permissions?: string[]; tags?: string[] }) {
  return platformFetch<{ role: IAMRole }>(`/roles/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify(data) });
}

export async function deleteIAMRole(id: string) {
  return platformFetch<void>(`/roles/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listIAMAPIKeys() {
  const res = await platformFetch<{ api_keys: IAMAPIKey[] | null }>('/api-keys');
  return { api_keys: res.api_keys ?? [] };
}

export async function createIAMAPIKey(data: { name: string; expires_in_days?: number; scopes?: string[]; tags?: string[] }) {
  return platformFetch<{ api_key: IAMAPIKey; secret: string }>('/api-keys', { method: 'POST', body: JSON.stringify(data) });
}

export async function updateIAMAPIKey(id: string, data: { tags?: string[] }) {
  return platformFetch<{ api_key: IAMAPIKey }>(`/api-keys/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify(data) });
}

export async function revokeIAMAPIKey(id: string) {
  return platformFetch<void>(`/api-keys/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export interface DashboardSummary {
  vms: { total: number; running?: number; error?: number };
  volumes: { total: number };
  vpcs: { total: number };
  networks: { total: number };
  security_groups: { total: number };
  health: 'ok' | 'warning' | 'critical';
  recent_activity: Array<{
    type: string;
    name: string;
    display_name?: string;
    state: string;
    updated_at?: string;
    path: string;
  }>;
  hosts?: ClusterMetrics;
  storage?: StorageSummary;
  addons?: AddonsHealth;
}

export interface ClusterMetrics {
  nodes: number;
  nodes_ready: number;
  cpu_capacity_millicores: number;
  cpu_allocatable_millicores: number;
  memory_capacity_bytes: number;
  memory_allocatable_bytes: number;
  kubelet_versions: string[];
  os_images: string[];
  os_architectures: string[];
  collected_at: string;
  usage?: ClusterUsage;
}

export interface ClusterUsage {
  cpu_usage_millicores: number;
  memory_usage_bytes: number;
  window_seconds: number;
  collected_at: string;
}

export interface StorageSummary {
  total_bytes: number;
  bound_bytes: number;
  available_bytes: number;
  count: number;
}

export interface AddonHealth {
  name: string;
  status: 'ok' | 'absent' | 'unknown';
  detail?: string;
}

export interface AddonsHealth {
  addons: AddonHealth[];
  checked_at: string;
}

export interface SearchHit {
  type: string;
  id: string;
  name: string;
  subtitle?: string;
  path: string;
}

export interface NotificationItem {
  id: string;
  level: 'info' | 'warning' | 'error';
  title: string;
  message: string;
  path?: string;
  created_at?: string;
}

export async function getDashboardSummary() {
  return platformFetch<DashboardSummary>('/dashboard/summary');
}

export async function globalSearch(q: string) {
  return platformFetch<{ results: SearchHit[] }>(`/search?q=${encodeURIComponent(q)}`);
}

export async function listNotifications() {
  return platformFetch<{ notifications: NotificationItem[] }>('/notifications');
}

export interface VKSCondition {
  type: string;
  status: string;
  reason?: string;
  message?: string;
}

export interface VKSCluster {
  name: string;
  tenant_id: string;
  namespace: string;
  kubernetes_version: string;
  control_plane?: {
    service_type?: string;
    address?: string;
    port?: number;
  };
  workers: {
    count: number;
    template_ref: { name: string };
    offering_ref: { name: string };
    network_ref: { name: string };
    ssh_key_refs?: Array<{ name: string }>;
  };
  phase?: string;
  control_plane_endpoint?: string;
  ready_workers?: number;
  kubeconfig_secret_ref?: string;
  tcp_namespace?: string;
  tcp_name?: string;
  tags?: string[];
  created_at?: string;
  conditions?: VKSCondition[];
}

export interface VKSNamespaceSummary {
  name: string;
  pod_count: number;
}

export interface VKSPodTotals {
  running: number;
  pending: number;
  failed: number;
  other: number;
}

export interface VKSGuestNode {
  name: string;
  ready: boolean;
}

export interface VKSClusterSummary {
  namespaces?: VKSNamespaceSummary[];
  pod_totals?: VKSPodTotals;
  guest_nodes?: VKSGuestNode[];
  message?: string;
}

export interface CreateVKSClusterInput {
  name: string;
  kubernetes_version: string;
  control_plane?: {
    service_type?: string;
    address?: string;
    port?: number;
  };
  workers: {
    count: number;
    template_ref: { name: string };
    offering_ref: { name: string };
    network_ref: { name: string };
    ssh_key_refs?: Array<{ name: string }>;
  };
  tags?: string[];
}

export async function listVKSClusters() {
  const res = await platformFetch<{ clusters: VKSCluster[] | null }>('/vks/clusters');
  return { clusters: res.clusters ?? [] };
}

export async function getVKSCluster(name: string) {
  return platformFetch<{ cluster: VKSCluster }>(`/vks/clusters/${encodeURIComponent(name)}`);
}

export async function getVKSClusterSummary(name: string) {
  return platformFetch<{ summary: VKSClusterSummary }>(
    `/vks/clusters/${encodeURIComponent(name)}/summary`,
  );
}

export async function createVKSCluster(data: CreateVKSClusterInput) {
  return platformFetch<{ cluster: VKSCluster }>('/vks/clusters', {
    method: 'POST',
    body: JSON.stringify(data),
  });
}

export async function updateVKSCluster(name: string, data: { tags: string[] }) {
  return platformFetch<{ cluster: VKSCluster }>(`/vks/clusters/${encodeURIComponent(name)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  });
}

export async function deleteVKSCluster(name: string) {
  return platformFetch<{ status: string }>(`/vks/clusters/${encodeURIComponent(name)}`, {
    method: 'DELETE',
  });
}

/** Downloads admin kubeconfig YAML (not JSON). */
export async function downloadVKSKubeconfig(name: string): Promise<Blob> {
  const token = getToken();
  const tenantId = getTenantId();
  const headers: Record<string, string> = {};
  if (token) headers.Authorization = `Bearer ${token}`;
  if (tenantId) headers['X-Tenant-ID'] = tenantId;
  const res = await fetch(`${API_BASE}/vks/clusters/${encodeURIComponent(name)}/kubeconfig`, { headers });
  if (res.status === 401) {
    dispatchUnauthorized();
    throw new Error('Session expired');
  }
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    throw new Error((body as { error?: string }).error || res.statusText);
  }
  return res.blob();
}

