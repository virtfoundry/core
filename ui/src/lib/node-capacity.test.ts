import { expect, it } from 'vitest';
import type { NodeCapacity, ServiceOffering } from './platform-api';
import { vmsThatFit } from './node-capacity';

const GiB = 1024 ** 3;
const node: NodeCapacity = {
  name: 'n1', cpu_allocatable_millicores: 8000, cpu_reserved_millicores: 3000,
  memory_allocatable_bytes: 32 * GiB, memory_reserved_bytes: 11 * GiB, pods_allocatable: 110, pods: 100, vms: 2, cpu_manager: true,
};
const offering = (cpu: number, memory_mi: number, dedicated_cpu = false) => ({ cpu, memory_mi, dedicated_cpu }) as ServiceOffering;

it('counts VMs by free memory, pod slots and dedicated CPU', () => {
  expect(vmsThatFit(node, offering(4, 4096))).toBe(5);
  expect(vmsThatFit(node, offering(4, 4096, true))).toBe(1);
  expect(vmsThatFit(node, offering(1, 512))).toBe(10);
  expect(vmsThatFit({ ...node, memory_reserved_bytes: 40 * GiB }, offering(1, 512))).toBe(0);
  expect(vmsThatFit({ ...node, cpu_manager: false }, offering(4, 4096, true))).toBe(0);
  expect(vmsThatFit({ ...node, cpu_reserved_millicores: 8000 }, offering(1, 512))).toBe(0);
  expect(vmsThatFit({ ...node, blocker: 'cordoned' }, offering(1, 512))).toBe(0);
});
