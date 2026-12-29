import type { NodeCapacity, ServiceOffering } from './platform-api';

const MiB = 1024 ** 2;

/**
 * Upper bound of new VMs of an offering on a node. Memory is reserved in full;
 * vCPUs only for dedicated offerings, which also need the CPU manager. KubeVirt
 * reserves a fraction of a shared vCPU and a little more memory per VM, which
 * the API cannot see: without any free CPU, though, nothing fits.
 */
export function vmsThatFit(node: NodeCapacity, offering: ServiceOffering): number {
  const freeCpu = node.cpu_allocatable_millicores - node.cpu_reserved_millicores;
  if (node.blocker || offering.memory_mi <= 0 || freeCpu <= 0) return 0;
  if (offering.dedicated_cpu && !node.cpu_manager) return 0;
  const limits = [
    (node.memory_allocatable_bytes - node.memory_reserved_bytes) / (offering.memory_mi * MiB),
    node.pods_allocatable - node.pods,
  ];
  if (offering.dedicated_cpu) {
    limits.push(freeCpu / (offering.cpu * 1000));
  }
  return Math.max(0, Math.floor(Math.min(...limits)));
}
