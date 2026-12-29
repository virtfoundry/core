import {
  createLBListener, createLoadBalancer, createTargetGroup, deleteLoadBalancer, deleteTargetGroup, registerTarget,
} from './platform-api';
import type { LoadBalancer, PlatformVM, TargetGroup } from './platform-api';
import { PUBLIC_NETWORK_ID } from './networks';

/** Lowercase letters, digits and hyphens: the name becomes a Kubernetes Service name (`lb-<name>`, 63 max). */
export const LB_NAME_PATTERN = '[a-z0-9]([a-z0-9\\-]*[a-z0-9])?';
export const LB_NAME_MAX = 50;

/** Same rule as the API: a pod network address is not a target when the VM has another one. */
export function vmTargetIP(vm: PlatformVM): string {
  if (vm.ip && !vm.ip.startsWith('10.233.')) return vm.ip;
  return vm.nics?.find((n) => n.ip)?.ip ?? vm.ip ?? '';
}

/** Tenant networks are local to a node; the pod network and the shared public network are not. */
export function onTenantNetwork(vm: PlatformVM): boolean {
  const ip = vmTargetIP(vm);
  const network = vm.nics?.find((n) => n.ip === ip)?.network_id;
  return !!network && network !== PUBLIC_NETWORK_ID;
}

export function groupsOf(lb: LoadBalancer, groups: TargetGroup[]): TargetGroup[] {
  const ids = new Set((lb.listeners ?? []).map((l) => l.target_group_id));
  return groups.filter((g) => ids.has(g.id));
}

/** VMs behind the load balancer; a VM in two groups counts once. */
export function vmIdsBehind(lb: LoadBalancer, groups: TargetGroup[]): string[] {
  return [...new Set(groupsOf(lb, groups).flatMap((g) => (g.targets ?? []).map((t) => t.vm_id)))];
}

/** The address goes with the last port; the API can still answer with it for a moment. */
export const lbAddress = (lb: LoadBalancer) => (lb.listeners?.length ? lb.vip : undefined);

/** Poll while the operator has work to do: it assigns the address after the first port and retries on error. */
export const lbPollInterval = (lbs?: LoadBalancer[]) =>
  (lbs ?? []).some((lb) => lb.listeners?.length && (!lb.vip || lb.state === 'Error')) ? 5_000 : false;

const liveApi = { createLoadBalancer, createTargetGroup, registerTarget, createLBListener, deleteLoadBalancer, deleteTargetGroup };

export const groupNameFor = (name: string, targetPort: number) => `${name}-${targetPort}`;

/** Creates the group with its VMs. Removes it again when a step fails. */
export async function createGroupWithVMs(
  input: { name: string; port: number; vmIds: string[] },
  api: Pick<typeof liveApi, 'createTargetGroup' | 'registerTarget' | 'deleteTargetGroup'> = liveApi,
): Promise<TargetGroup> {
  const { target_group: group } = await api.createTargetGroup({ name: input.name, port: input.port });
  try {
    // One at a time: every target is a write to the same object.
    for (const id of input.vmIds) await api.registerTarget(group.id, id);
  } catch (err) {
    await api.deleteTargetGroup(group.id).catch(() => undefined);
    throw err;
  }
  return group;
}

/** Load balancer, group, VMs and port, in that order. Undoes what it created when a step fails. */
export async function createFullLoadBalancer(
  input: { name: string; port: number; targetPort: number; vmIds: string[] },
  api = liveApi,
): Promise<LoadBalancer> {
  const { load_balancer: lb } = await api.createLoadBalancer({ name: input.name });
  let group: TargetGroup | undefined;
  try {
    group = await createGroupWithVMs({ name: groupNameFor(input.name, input.targetPort), port: input.targetPort, vmIds: input.vmIds }, api);
    await api.createLBListener(lb.id, { port: input.port, target_group_id: group.id });
  } catch (err) {
    await api.deleteLoadBalancer(lb.id).catch(() => undefined);
    if (group) await api.deleteTargetGroup(group.id).catch(() => undefined);
    throw err;
  }
  return lb;
}
