import { describe, expect, it, vi } from 'vitest';
import { createFullLoadBalancer, lbAddress, lbPollInterval, onTenantNetwork, vmIdsBehind, vmTargetIP } from './load-balancers';
import { PUBLIC_NETWORK_ID } from './networks';
import type { LoadBalancer, PlatformVM, TargetGroup } from './platform-api';

const vm = (over: Partial<PlatformVM>) => ({ id: 'v', name: 'v', namespace: 'n', state: 'running', cpu: 1, memory_mi: 1, ...over }) as PlatformVM;
const lb = (over: Partial<LoadBalancer>) => ({ id: 'lb', name: 'lb', namespace: 'n', service_name: 'lb-lb', state: 'Creating', ...over }) as LoadBalancer;
const listener = (group: string, port = 80) => ({ id: `${group}-${port}`, load_balancer_id: 'lb', protocol: 'tcp', port, target_group_id: group });

function fakeApi(failOn?: string) {
  const calls: string[] = [];
  const step = <T,>(name: string, result: T) => vi.fn(async (..._args: unknown[]) => {
    calls.push(name);
    if (name === failOn) throw new Error(name);
    return result;
  });
  return {
    calls,
    api: {
      createLoadBalancer: step('lb', { load_balancer: lb({}) }),
      createTargetGroup: step('group', { target_group: { id: 'g' } as TargetGroup }),
      registerTarget: step('target', { target: {} }),
      createLBListener: step('listener', { listener: {} }),
      deleteLoadBalancer: step('undo-lb', {}),
      deleteTargetGroup: step('undo-group', {}),
    } as unknown as NonNullable<Parameters<typeof createFullLoadBalancer>[1]>,
  };
}
const input = { name: 'web', port: 443, targetPort: 8443, vmIds: ['a', 'b'] };

describe('createFullLoadBalancer', () => {
  it('opens the port last, when the VMs are in the group', async () => {
    const { api, calls } = fakeApi();
    await createFullLoadBalancer(input, api);
    expect(calls).toEqual(['lb', 'group', 'target', 'target', 'listener']);
    expect(api.createTargetGroup).toHaveBeenCalledWith({ name: 'web-8443', port: 8443 });
  });

  it.each([
    ['lb', ['lb']],
    ['group', ['lb', 'group', 'undo-lb']],
    ['target', ['lb', 'group', 'target', 'undo-group', 'undo-lb']],
    ['listener', ['lb', 'group', 'target', 'target', 'listener', 'undo-lb', 'undo-group']],
  ])('undoes only what it created when %s fails', async (failOn, expected) => {
    const { api, calls } = fakeApi(failOn);
    await expect(createFullLoadBalancer(input, api)).rejects.toThrow(failOn);
    expect(calls).toEqual(expected);
  });
});

describe('load balancer helpers', () => {
  it('counts a VM in two groups once', () => {
    const t = (id: string) => ({ id, target_group_id: '', vm_id: id, ip: '', port: 1 });
    const groups = [{ id: 'g1', targets: [t('a'), t('b')] }, { id: 'g2', targets: [t('a')] }, { id: 'g3', targets: [t('z')] }] as TargetGroup[];
    expect(vmIdsBehind(lb({ listeners: [listener('g1'), listener('g2', 81)] }), groups)).toEqual(['a', 'b']);
  });

  it('polls only while the operator has work to do', () => {
    const open = { listeners: [listener('g')] };
    expect(lbPollInterval([lb({})])).toBe(false);
    expect(lbPollInterval([lb(open)])).toBe(5_000);
    expect(lbPollInterval([lb({ ...open, vip: '10.0.0.1', state: 'Active' })])).toBe(false);
    expect(lbPollInterval([lb({ ...open, vip: '10.0.0.1', state: 'Error' })])).toBe(5_000);
  });

  it('has no address without a port', () => {
    expect(lbAddress(lb({ vip: '10.0.0.1' }))).toBeUndefined();
    expect(lbAddress(lb({ vip: '10.0.0.1', listeners: [listener('g')] }))).toBe('10.0.0.1');
  });

  it('picks the address the API registers', () => {
    const nics = [{ name: 'n', ip: '10.0.1.5', network_id: 'net' }];
    expect(vmTargetIP(vm({ ip: '10.233.0.7', nics }))).toBe('10.0.1.5');
    expect(vmTargetIP(vm({ ip: '10.0.1.9', nics }))).toBe('10.0.1.9');
    expect(vmTargetIP(vm({}))).toBe('');
    expect(onTenantNetwork(vm({ nics }))).toBe(true);
    expect(onTenantNetwork(vm({ ip: '10.233.0.7' }))).toBe(false);
    expect(onTenantNetwork(vm({ nics: [{ name: 'n', ip: '1.2.3.4', network_id: PUBLIC_NETWORK_ID }] }))).toBe(false);
  });
});
