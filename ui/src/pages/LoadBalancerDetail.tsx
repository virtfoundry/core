import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { ArrowLeft, Copy, Plus, Server, Trash2, X } from 'lucide-react';
import clsx from 'clsx';
import {
  deleteLBListener, deleteLoadBalancer, deregisterTarget, listLoadBalancers, listTargetGroups, listVMs, registerTarget,
} from '../lib/platform-api';
import type { LBListener, LBTarget, PlatformVM, TargetGroup } from '../lib/platform-api';
import { lbPollInterval, onTenantNetwork, vmIdsBehind, vmTargetIP } from '../lib/load-balancers';
import { effectiveVmState } from '../lib/vm-display';
import { queryKeys } from '../lib/query-keys';
import { useNeedsTenant } from '../store/hooks';
import { useI18n } from '../lib/i18n';
import { useCopyToClipboard } from '../hooks/useCopyToClipboard';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { NodeLocalNotice, OpenPortModal, RegisterVMsModal, useInvalidateLoadBalancers } from '../components/LoadBalancerForms';
import { RefreshButton } from '../components/RefreshButton';
import { StatusBadge } from '../components/StatusBadge';
import { KeyValueList, PageHeader, SurfaceCard, TenantRequiredNotice, TerminalBlock, toolbarBtnClass } from '../components/shell';
import { LBStatus } from './LoadBalancers';

const Wire = () => <span aria-hidden className="hidden xl:block flex-[0_1_40px] min-w-4 h-0.5 bg-outline-variant" />;

const nodeBox = 'min-w-0 xl:shrink-0 flex flex-col gap-0.5 px-3.5 py-3 rounded-lg border border-card-border bg-sunk';

export function LoadBalancerDetail() {
  const { t, formatDate } = useI18n();
  const { id = '' } = useParams();
  const navigate = useNavigate();
  const needsTenant = useNeedsTenant();
  const invalidate = useInvalidateLoadBalancers();
  const { state: copyState, copy } = useCopyToClipboard();
  const [openPort, setOpenPort] = useState(false);
  const [registerIn, setRegisterIn] = useState<TargetGroup | null>(null);
  const [closing, setClosing] = useState<LBListener | null>(null);
  const [deleting, setDeleting] = useState(false);

  // There is no single-item route: the lists carry listeners and targets.
  const lbQuery = useQuery({
    queryKey: queryKeys.loadBalancers,
    queryFn: listLoadBalancers,
    enabled: !needsTenant,
    refetchInterval: (q) => lbPollInterval(q.state.data?.load_balancers),
  });
  const groupQuery = useQuery({ queryKey: queryKeys.targetGroups, queryFn: listTargetGroups, enabled: !needsTenant });
  const vmQuery = useQuery({ queryKey: queryKeys.vms, queryFn: listVMs, enabled: !needsTenant });

  const removeLB = useMutation({
    mutationFn: () => deleteLoadBalancer(id),
    onSuccess: () => navigate('/load-balancers'),
    onSettled: invalidate,
  });
  const closePort = useMutation({
    mutationFn: (listenerId: string) => deleteLBListener(id, listenerId),
    onSuccess: () => setClosing(null),
    onSettled: invalidate,
  });
  const targetChange = useMutation({
    mutationFn: ({ target, action }: { target: LBTarget; action: 'refresh' | 'remove' }): Promise<unknown> =>
      action === 'refresh' ? registerTarget(target.target_group_id, target.vm_id) : deregisterTarget(target.target_group_id, target.id),
    onSettled: invalidate,
  });

  if (needsTenant) return <TenantRequiredNotice message={t('common.selectTenant')} />;
  if (lbQuery.isLoading) return <div className="text-center py-12 text-on-surface-variant">{t('common.loading')}</div>;

  const lb = lbQuery.data?.load_balancers.find((x) => x.id === id);
  if (!lb) {
    return (
      <div className="flex flex-col items-center gap-4 py-16 text-center">
        <h1 className="m-0 text-title-lg font-semibold text-on-surface">{t('lb.notFound')}</h1>
        {lbQuery.error && <p className="m-0 text-error">{lbQuery.error.message}</p>}
        <Link to="/load-balancers" className="btn-secondary"><ArrowLeft size={16} /> {t('nav.loadBalancers')}</Link>
      </div>
    );
  }

  const groups = groupQuery.data?.target_groups ?? [];
  const vms = vmQuery.data?.vms ?? [];
  const listeners = [...(lb.listeners ?? [])].sort((a, b) => a.port - b.port);
  const behind = vmIdsBehind(lb, groups);
  const showNotice = vms.some((vm) => behind.includes(vm.id) && onTenantNetwork(vm));

  const targetRow = (target: LBTarget, group: TargetGroup, vm?: PlatformVM) => {
    const name = vm ? vm.display_name || vm.name : vmQuery.data ? t('lb.vmGone') : target.ip;
    // The address is fixed when the VM is registered; a stop and start can change it.
    const stale = !!vm && !!vmTargetIP(vm) && vmTargetIP(vm) !== target.ip;
    return (
      <div key={target.id} className={clsx('flex flex-wrap items-center gap-3 px-3.5 py-2.5 rounded-lg border bg-card', stale ? 'border-warn-fg' : 'border-card-border')}>
        <Server size={18} strokeWidth={1.7} className="hidden sm:block shrink-0 text-on-surface-variant" aria-hidden />
        <span className="flex-1 min-w-[110px] flex flex-col gap-0.5">
          {vm ? <Link to={`/vms/${encodeURIComponent(vm.name)}`} className="font-medium text-on-surface hover:underline">{name}</Link> : <span className="font-medium">{name}</span>}
          <span className="text-[13px] text-on-surface-variant">
            <span className="font-mono">{`${target.ip}:${group.port}`}</span>
            {vm?.host_name && ` ${t('lb.onNode').replace('{node}', vm.host_name)}`}
          </span>
        </span>
        {vm && <StatusBadge status={effectiveVmState(vm)} />}
        <button
          type="button"
          onClick={() => targetChange.mutate({ target, action: 'remove' })}
          disabled={targetChange.isPending}
          aria-label={t('lb.deregister').replace('{vm}', name)}
          title={t('lb.deregister').replace('{vm}', name)}
          className="btn-icon-neutral"
        >
          <X size={14} />
        </button>
        {stale && (
          <div className="basis-full flex flex-wrap items-center gap-3 text-[13px]">
            <span className="flex-1 text-warn-fg">{t('lb.ipChanged').replace('{ip}', vmTargetIP(vm))}</span>
            <button type="button" onClick={() => targetChange.mutate({ target, action: 'refresh' })} disabled={targetChange.isPending} className={toolbarBtnClass}>
              {t('lb.refreshIp')}
            </button>
          </div>
        )}
      </div>
    );
  };

  const route = (l: LBListener, i: number) => {
    const group = groups.find((g) => g.id === l.target_group_id);
    const first = i === 0;
    const last = i === listeners.length - 1;
    return (
      <li key={l.id} className="relative flex flex-wrap xl:flex-nowrap items-center gap-2 xl:gap-0 py-3.5">
        {listeners.length > 1 && (
          <span aria-hidden className={clsx('hidden xl:block absolute left-0 w-0.5 bg-outline-variant', first ? 'top-1/2' : 'top-0', last ? 'bottom-1/2' : 'bottom-0')} />
        )}
        <Wire />
        <div className={clsx(nodeBox, 'w-[112px] xl:w-[132px]')}>
          <span className="flex items-center justify-between gap-1">
            <span className="font-mono text-xl leading-6 font-medium">{l.port}</span>
            <button
              type="button"
              onClick={() => { closePort.reset(); setClosing(l); }}
              aria-label={t('lb.closePort').replace('{port}', String(l.port))}
              title={t('lb.closePort').replace('{port}', String(l.port))}
              className="btn-icon text-on-surface-variant hover:text-bad-fg"
            >
              <Trash2 size={14} />
            </button>
          </span>
          <span className="text-[13px] text-on-surface-variant">{l.protocol.toUpperCase()}</span>
        </div>
        <Wire />
        <div className={clsx(nodeBox, 'flex-1 xl:flex-none xl:w-[190px]')}>
          <span className="font-medium leading-6 break-words">{group?.name ?? t('lb.groupGone')}</span>
          {group && <span className="text-[13px] text-on-surface-variant">{t('lb.portOnVm').replace('{port}', String(group.port))}</span>}
        </div>
        <Wire />
        <div className="basis-full xl:basis-[280px] xl:grow xl:min-w-[260px] flex flex-col gap-2">
          {group?.targets?.map((target) => targetRow(target, group, vms.find((vm) => vm.id === target.vm_id)))}
          {!group?.targets?.length && (
            <div className="flex flex-wrap items-center gap-3 px-3.5 py-3 rounded-lg border border-dashed border-warn-fg">
              <span className="flex-1 min-w-[150px] leading-5">{t(group ? 'lb.groupEmpty' : 'lb.groupGoneHint')}</span>
            </div>
          )}
          {group && (
            <button type="button" onClick={() => setRegisterIn(group)} className={clsx(toolbarBtnClass, 'self-start')}>
              <Plus size={14} /> {t('lb.registerVm')}
            </button>
          )}
        </div>
      </li>
    );
  };

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        breadcrumb={`${t('nav.loadBalancers')} / ${lb.name}`}
        title={lb.name}
        subtitle={lb.description}
        status={<LBStatus lb={lb} />}
        actions={
          <>
            <RefreshButton
              compact
              onRefresh={() => { void lbQuery.refetch(); void groupQuery.refetch(); void vmQuery.refetch(); }}
              isFetching={lbQuery.isRefetching}
              dataUpdatedAt={lbQuery.dataUpdatedAt}
            />
            <button type="button" onClick={() => { removeLB.reset(); setDeleting(true); }} className="btn-secondary !text-bad-fg">{t('common.delete')}</button>
            <button type="button" onClick={() => setOpenPort(true)} className="btn-primary"><Plus size={18} /> {t('lb.openPort')}</button>
          </>
        }
      />

      {showNotice && <NodeLocalNotice />}
      {vmQuery.error && <p role="alert" className="m-0 text-error text-sm">{t('lb.vmsUnavailable')} {vmQuery.error.message}</p>}
      {targetChange.error && <p role="alert" className="m-0 text-error text-sm">{targetChange.error.message}</p>}

      <SurfaceCard title={t('lb.trafficPath')}>
        {listeners.length === 0 ? (
          <p className="m-0 py-6 text-center text-on-surface-variant">{t('lb.noPortHint')}</p>
        ) : groupQuery.isLoading ? (
          <p className="m-0 py-6 text-center text-on-surface-variant">{t('common.loading')}</p>
        ) : !groupQuery.data ? (
          <p className="m-0 py-6 text-center text-error">{groupQuery.error?.message}</p>
        ) : (
          <div className="overflow-x-auto">
            <div className="flex flex-col xl:flex-row xl:items-center xl:min-w-[960px]">
              <div className="shrink-0 xl:w-[210px] flex flex-col gap-1.5 px-[18px] py-5 rounded-[10px] bg-[#14499E] text-white">
                <span className="text-[13px] text-[#DBE1FF]">{t('lb.publicIp')}</span>
                {lb.vip ? (
                  <>
                    <span className="font-mono text-xl leading-[26px] font-medium break-all">{lb.vip}</span>
                    <button
                      type="button"
                      onClick={() => void copy(lb.vip ?? '')}
                      className="self-start mt-1.5 h-8 px-2.5 inline-flex items-center gap-1.5 rounded-lg border border-[#B4C5FF] text-[13px]"
                    >
                      <Copy size={14} /> <span aria-live="polite">{t(copyState === 'copied' ? 'common.copied' : copyState === 'error' ? 'common.copyError' : 'lb.copyIp')}</span>
                    </button>
                  </>
                ) : (
                  <span className="leading-[21px]">{t('lb.addressPending')}</span>
                )}
              </div>
              <span aria-hidden className="hidden xl:block shrink-0 w-7 h-0.5 bg-outline-variant" />
              <ul className="flex-1 min-w-0 m-0 p-0 list-none divide-y divide-line3 xl:divide-y-0">{listeners.map(route)}</ul>
            </div>
          </div>
        )}
      </SurfaceCard>

      <div className="flex flex-wrap gap-6">
        <SurfaceCard title={t('lb.details')} className="flex-[1_1_380px] min-w-0">
          <KeyValueList
            rows={[
              { k: t('lb.k8sService'), v: lb.service_name, mono: true },
              { k: t('tenants.namespace'), v: lb.namespace, mono: true },
              { k: t('common.created'), v: formatDate(lb.created_at) },
            ]}
          />
        </SurfaceCard>
        {lb.vip && listeners.length > 0 && (
          <SurfaceCard title={t('lb.testTitle')} className="flex-[1_1_380px] min-w-0">
            <TerminalBlock lines={listeners.filter((l) => l.protocol === 'tcp').map((l) => ({ text: `nc -vz ${lb.vip} ${l.port}` }))} />
            <p className="mt-4 mb-0 leading-[21px] text-on-surface-variant">{t('lb.testHint')}</p>
          </SurfaceCard>
        )}
      </div>

      {openPort && <OpenPortModal lb={lb} groups={groups} onClose={() => setOpenPort(false)} />}
      {registerIn && <RegisterVMsModal group={registerIn} onClose={() => setRegisterIn(null)} />}
      <ConfirmDialog
        open={!!closing}
        onClose={() => setClosing(null)}
        onConfirm={() => closing && closePort.mutate(closing.id)}
        title={t('lb.closePort').replace('{port}', String(closing?.port ?? ''))}
        message={t(listeners.length === 1 ? 'lb.closeLastPortMessage' : 'lb.closePortMessage')}
        confirmLabel={t('lb.closePortConfirm')}
        loading={closePort.isPending}
        error={closePort.error?.message}
      />
      <ConfirmDialog
        open={deleting}
        onClose={() => setDeleting(false)}
        onConfirm={() => removeLB.mutate()}
        title={t('lb.deleteTitle')}
        message={t('lb.deleteMessage')}
        resourceName={lb.name}
        loading={removeLB.isPending}
        error={removeLB.error?.message}
      />
    </div>
  );
}
