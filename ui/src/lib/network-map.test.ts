import { describe, expect, it } from 'vitest';
import type { Network, PlatformVM } from './platform-api';
import { PUBLIC_NETWORK_ID } from './networks';
import { buildNetworkMap, reach } from './network-map';

const net = (id: string, network_type: Network['network_type'] = 'isolated') => ({ id, name: id, cidr: '', state: 'Ready', network_type }) as Network;
const vm = (id: string, host_name: string, nets: string[], state = 'Running') =>
  ({ id, name: id, state, host_name, nics: nets.map((network_id) => ({ name: network_id, network_id })) }) as PlatformVM;

const a = vm('a', 'n1', ['web']);
const vms = [
  a, vm('b', 'n1', ['web']), vm('c', 'n2', ['web', 'db']), vm('d', 'n1', ['db']),
  vm('off', 'n1', ['web'], 'Stopped'), vm('lost', '', ['web']), vm('pub', 'n1', [PUBLIC_NETWORK_ID]),
];

describe('network map', () => {
  const map = buildNetworkMap([net('web'), net('db'), net(PUBLIC_NETWORK_ID, 'shared')], vms);

  it('claims reach only inside a subnet and between known nodes', () => {
    const from = (to: string) => reach(a, vms.find((v) => v.id === to)!, map.subnetIds);
    expect(['a', 'b', 'c', 'd', 'off', 'lost', 'pub'].map(from)).toEqual(['self', 'yes', 'no', 'none', 'none', 'none', 'none']);
  });

  it('puts a VM in every subnet it has, and stopped ones without a node', () => {
    expect(map.rows.map((r) => r.subnet.id)).toEqual(['db', 'web']);
    expect(map.nodes).toEqual(['n1', 'n2']);
    expect(map.rows[0].cells.get('n2')?.map((v) => v.id)).toEqual(['c']);
    expect(map.rows[1].cells.get('')?.map((v) => v.id)).toEqual(['lost', 'off']);
    expect(map.unplaced).toBe(1);
  });

  it('does not claim two public VMs share a subnet', () => {
    expect(reach(vm('x', 'n1', [PUBLIC_NETWORK_ID]), vm('y', 'n2', [PUBLIC_NETWORK_ID]), map.subnetIds)).toBe('none');
  });
});
