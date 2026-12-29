import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router-dom';
import { listTargetGroups, listVMs } from '../lib/platform-api';
import { createFullLoadBalancer, groupNameFor, onTenantNetwork } from '../lib/load-balancers';
import { queryKeys } from '../lib/query-keys';
import { useNeedsTenant } from '../store/hooks';
import { useI18n } from '../lib/i18n';
import { NameField, NodeLocalNotice, PortField, useInvalidateLoadBalancers, VMPicker } from '../components/LoadBalancerForms';
import { KeyValueList, PageHeader, SurfaceCard, TenantRequiredNotice } from '../components/shell';

export function LoadBalancerCreate() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const needsTenant = useNeedsTenant();
  const invalidate = useInvalidateLoadBalancers();
  const [name, setName] = useState('');
  const [port, setPort] = useState('80');
  const [targetPort, setTargetPort] = useState('8080');
  const [vmIds, setVmIds] = useState<string[]>([]);
  const { data } = useQuery({ queryKey: queryKeys.vms, queryFn: listVMs, enabled: !needsTenant });

  const { data: groupData } = useQuery({ queryKey: queryKeys.targetGroups, queryFn: listTargetGroups, enabled: !needsTenant });
  const groupName = groupNameFor(name, Number(targetPort));
  // Deleting a load balancer keeps its group, so the same name comes back here.
  const groupTaken = !!groupData?.target_groups.some((g) => g.name === groupName);

  const create = useMutation({
    mutationFn: () => createFullLoadBalancer({ name, port: Number(port), targetPort: Number(targetPort), vmIds }),
    onSuccess: (lb) => navigate(`/load-balancers/${lb.id}`),
    onSettled: invalidate,
  });

  if (needsTenant) return <TenantRequiredNotice message={t('common.selectTenant')} />;

  const picked = (data?.vms ?? []).filter((vm) => vmIds.includes(vm.id));

  return (
    <form onSubmit={(e) => { e.preventDefault(); create.mutate(); }} className="flex flex-col gap-6">
      <PageHeader breadcrumb={`${t('nav.loadBalancers')} / ${t('lb.new')}`} title={t('lb.new')} subtitle={t('lb.createSubtitle')} />
      <div className="flex flex-wrap items-start gap-6">
        <div className="flex-[999_1_520px] min-w-0 flex flex-col gap-6">
          <SurfaceCard title={t('lb.entry')}>
            <div className="grid sm:grid-cols-3 gap-4">
              <NameField id="lb-name" value={name} onChange={setName} />
              <PortField id="lb-port" label={t('lb.publicPort')} hint={t('lb.tcpOnly')} value={port} onChange={setPort} />
              <PortField id="lb-target-port" label={t('lb.targetPort')} hint={t('lb.targetPortHint')} value={targetPort} onChange={setTargetPort} />
            </div>
          </SurfaceCard>
          <SurfaceCard padding="none" title={t('lb.vmsReceiving')}>
            <div className="border-t border-line3"><VMPicker selected={vmIds} onChange={setVmIds} /></div>
          </SurfaceCard>
        </div>
        <SurfaceCard title={t('lb.summary')} className="flex-[1_1_320px] min-w-0">
          <div className="flex flex-col gap-4">
            <KeyValueList
              rows={[
                { k: t('lb.one'), v: name || '—' },
                { k: t('lb.publicIp'), v: t('lb.addressOnCreate') },
                { k: t('lb.connectionsOn'), v: `TCP ${port}`, mono: true },
                { k: t('lb.goTo'), v: `TCP ${targetPort}`, mono: true },
                { k: t('lb.targetGroup'), v: name ? groupName : '—' },
                { k: t('networks.vms'), v: picked.map((vm) => vm.display_name || vm.name).join(', ') || t('lb.noVm') },
              ]}
            />
            {picked.some(onTenantNetwork) && <NodeLocalNotice />}
            {picked.length === 0 && <p className="m-0 leading-[21px] text-on-surface-variant">{t('lb.createWithoutVm')}</p>}
            {groupTaken && <p role="alert" className="m-0 leading-[21px] text-error">{t('lb.groupTaken').replace('{group}', groupName)}</p>}
            {create.error && !groupTaken && <p role="alert" className="m-0 text-error text-sm">{create.error.message}</p>}
            <div className="flex flex-wrap gap-3">
              <button type="submit" disabled={create.isPending || groupTaken} className="btn-primary flex-[1_1_180px]">
                {create.isPending ? t('common.creating') : t('lb.create')}
              </button>
              <Link to="/load-balancers" className="btn-secondary">{t('common.cancel')}</Link>
            </div>
          </div>
        </SurfaceCard>
      </div>
    </form>
  );
}
