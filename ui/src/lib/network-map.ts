import type { Network, PlatformVM } from './platform-api';
import { isIsolatedNetwork } from './networks';
import { effectiveVmState, isVmRunning } from './vm-display';

/** Node running the VM, or '' when it is off or the API does not say. */
export function nodeOf(vm: PlatformVM): string {
  return isVmRunning(effectiveVmState(vm)) ? vm.host_name ?? '' : '';
}

export type Reach = 'self' | 'yes' | 'no' | 'none';

/**
 * Private subnets are a bridge on each node, so two VMs of the same subnet only
 * talk when they run on the same one. 'none' makes no claim: another subnet, or
 * a VM without a known node.
 */
export function reach(from: PlatformVM, to: PlatformVM, subnetIds: Set<string>): Reach {
  if (from.id === to.id) return 'self';
  const a = nodeOf(from);
  const b = nodeOf(to);
  const shares = from.nics?.some((n) => n.network_id && subnetIds.has(n.network_id)
    && to.nics?.some((m) => m.network_id === n.network_id));
  if (!shares || !a || !b) return 'none';
  return a === b ? 'yes' : 'no';
}

export interface MapRow {
  subnet: Network;
  /** VMs by node name; '' holds the ones without a known node. */
  cells: Map<string, PlatformVM[]>;
}

export function buildNetworkMap(networks: Network[], vms: PlatformVM[]) {
  const subnets = networks.filter(isIsolatedNetwork).sort((a, b) => a.name.localeCompare(b.name));
  const subnetIds = new Set(subnets.map((n) => n.id));
  const mapped = vms
    .filter((vm) => vm.nics?.some((n) => n.network_id && subnetIds.has(n.network_id)))
    .sort((a, b) => a.name.localeCompare(b.name));
  const rows: MapRow[] = subnets.map((subnet) => {
    const cells: MapRow['cells'] = new Map();
    for (const vm of mapped) {
      if (!vm.nics?.some((n) => n.network_id === subnet.id)) continue;
      const node = nodeOf(vm);
      cells.set(node, [...(cells.get(node) ?? []), vm]);
    }
    return { subnet, cells };
  });
  return {
    rows,
    subnetIds,
    vms: mapped,
    nodes: [...new Set(mapped.map(nodeOf).filter(Boolean))].sort(),
    /** Running, but the API does not say where: an operator older than status.nodeName. */
    unplaced: mapped.filter((vm) => isVmRunning(effectiveVmState(vm)) && !vm.host_name).length,
  };
}

export function ipOn(vm: PlatformVM, networkId: string): string {
  return vm.nics?.find((n) => n.network_id === networkId)?.ip || (vm.nics?.length === 1 ? vm.ip : '') || '';
}
