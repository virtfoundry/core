import { useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { Check, Map as MapIcon, X } from 'lucide-react';
import clsx from 'clsx';
import { listNetworks, listVMs, listVPCs } from '../lib/platform-api';
import type { PlatformVM } from '../lib/platform-api';
import { buildNetworkMap, ipOn, nodeOf, reach, type Reach } from '../lib/network-map';
import { effectiveVmState, isVmRunning } from '../lib/vm-display';
import { queryKeys } from '../lib/query-keys';
import { useNeedsTenant } from '../store/hooks';
import { useI18n, type TranslationKey } from '../lib/i18n';
import { RefreshButton } from '../components/RefreshButton';
import { StatusBadge } from '../components/StatusBadge';
import {
  EmptyState, InfoBanner, PageHeader, PageTable, PageTableBody, PageTableHead, PageTableTh, SurfaceCard, TenantRequiredNotice, toolbarBtnClass,
} from '../components/shell';

const LOOK: Record<Reach, string> = {
  self: 'border-accent bg-accent text-white',
  yes: 'border-ok-fg bg-ok-bg text-ok-fg',
  no: 'border-bad-fg bg-bad-bg text-bad-fg',
  none: 'border-outline-variant bg-card text-on-surface-variant hover:bg-sunk',
};
const LABEL: Record<Reach, TranslationKey> = {
  self: 'netmap.selected', yes: 'netmap.reaches', no: 'netmap.doesNotReach', none: 'netmap.noClaim',
};

const Mark = ({ kind, size = 16 }: { kind: Reach; size?: number }) => {
  if (kind === 'yes') return <Check size={size} strokeWidth={2.4} aria-hidden className="shrink-0" />;
  if (kind === 'no') return <X size={size} strokeWidth={2.4} aria-hidden className="shrink-0" />;
  return null;
};

/** Why a VM has no node on the map. An Error state does not say whether the guest is on. */
const noNode = (vm: PlatformVM) => {
  const state = effectiveVmState(vm);
  if (state.toLowerCase() === 'error') return 'netmap.failed';
  return isVmRunning(state) ? 'netmap.nodeUnknown' : 'netmap.notRunning';
};

export function NetworkMap() {
  const { t } = useI18n();
  const needsTenant = useNeedsTenant();
  const [picked, setPicked] = useState('');

  // VM events carry the node; the interval covers a console without the event stream.
  const vmQuery = useQuery({ queryKey: queryKeys.vms, queryFn: listVMs, enabled: !needsTenant, refetchInterval: 30_000 });
  const netQuery = useQuery({ queryKey: queryKeys.networks, queryFn: listNetworks, enabled: !needsTenant });
  const { data: vpcData } = useQuery({ queryKey: queryKeys.vpcs, queryFn: listVPCs, enabled: !needsTenant });

  if (needsTenant) return <TenantRequiredNotice message={t('common.selectTenant')} />;

  const { rows, vms, nodes, subnetIds, unplaced } = buildNetworkMap(netQuery.data?.networks ?? [], vmQuery.data?.vms ?? []);
  const current = vms.find((v) => v.id === picked) ?? vms.find((v) => nodeOf(v)) ?? vms[0];
  const error = vmQuery.error ?? netQuery.error;
  const columns = [...nodes, ''];
  const title = (vm: PlatformVM) => vm.display_name || vm.name;
  const where = (vm: PlatformVM) => {
    if (nodeOf(vm)) return t('netmap.onNode').replace('{node}', nodeOf(vm));
    return t(noNode(vm));
  };

  let body: ReactNode;
  if (vmQuery.isLoading || netQuery.isLoading) {
    body = <div className="text-center py-12 text-on-surface-variant">{t('common.loading')}</div>;
  } else if (error) {
    body = <InfoBanner variant="warning">{(error as Error).message}</InfoBanner>;
  } else if (!current) {
    body = (
      <SurfaceCard>
        <EmptyState icon={<MapIcon />} title={t('netmap.empty')} hint={t('netmap.emptyHint')}
          action={<Link to="/networks" className={toolbarBtnClass}>{t('nav.networks')}</Link>} />
      </SurfaceCard>
    );
  } else {
    const list = (kind: Reach) => vms.filter((vm) => reach(current, vm, subnetIds) === kind);
    const placed = !!nodeOf(current);
    body = (
      <>
        <InfoBanner><strong className="font-semibold">{t('netmap.notice')}</strong> {t('netmap.noticeHint')}</InfoBanner>
        {unplaced > 0 && <InfoBanner variant="warning">{t('netmap.unplaced').replace('{n}', String(unplaced))}</InfoBanner>}
        <div className="grid gap-6 items-start xl:grid-cols-[minmax(0,1fr)_320px]">
          <SurfaceCard padding="none">
            <PageTable minWidth={160 + columns.length * 145}>
              <PageTableHead>
                <PageTableTh className="w-[160px]">{t('netmap.subnet')}</PageTableTh>
                {columns.map((node) => <PageTableTh key={node}>{node ? <span className="font-mono">{node}</span> : t('netmap.noNode')}</PageTableTh>)}
              </PageTableHead>
              <PageTableBody>
                {rows.map(({ subnet, cells }) => {
                  const vpc = vpcData?.vpcs.find((v) => v.id === subnet.vpc_id);
                  return (
                    <tr key={subnet.id} className="align-top">
                      <th scope="row" className="pl-5 pr-3 py-4 text-left font-normal">
                        <span className="block text-sm font-semibold">{subnet.name}</span>
                        <span className="block font-mono text-[13px] text-on-surface-variant">{subnet.cidr}</span>
                        {vpc && <span className="block text-[13px] text-on-surface-variant">VPC {vpc.name}</span>}
                      </th>
                      {columns.map((node) => (
                        <td key={node} className="px-2.5 py-3 border-l border-line3">
                          <div className="flex flex-col gap-2">
                            {cells.get(node)?.map((vm) => {
                              const kind = reach(current, vm, subnetIds);
                              return (
                                <button key={vm.id} type="button" aria-pressed={kind === 'self'} onClick={() => setPicked(vm.id)}
                                  className={clsx('flex items-center gap-2 min-h-11 px-2.5 py-1.5 rounded-lg border text-left transition-colors', LOOK[kind])}>
                                  <span className="flex-1 min-w-0">
                                    <span className="block text-sm font-medium break-words">{title(vm)}</span>
                                    <span className="block font-mono text-xs">{ipOn(vm, subnet.id) || '—'}</span>
                                  </span>
                                  <Mark kind={kind} />
                                  {kind !== 'self' && <span className="sr-only">{t(LABEL[kind])}</span>}
                                </button>
                              );
                            })}
                          </div>
                        </td>
                      ))}
                    </tr>
                  );
                })}
              </PageTableBody>
            </PageTable>
            <ul className="m-0 px-5 py-3.5 list-none flex flex-wrap gap-x-6 gap-y-2 border-t border-card-border text-[13px]">
              {(Object.keys(LABEL) as Reach[]).map((kind) => (
                <li key={kind} className="flex items-center gap-2">
                  <span aria-hidden className={clsx('inline-flex items-center justify-center w-5 h-5 rounded border', LOOK[kind])}><Mark kind={kind} size={14} /></span>
                  {t(LABEL[kind])}
                </li>
              ))}
            </ul>
          </SurfaceCard>

          <SurfaceCard>
            <div aria-live="polite" className="flex flex-col gap-5">
              <div className="flex flex-col gap-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <h2 className="m-0 text-xl font-semibold break-words min-w-0">{title(current)}</h2>
                  <StatusBadge status={effectiveVmState(current)} />
                </div>
                <span className="text-on-surface-variant text-sm">{current.ip && <span className="font-mono">{current.ip} </span>}{where(current)}</span>
              </div>
              {placed ? ([['yes', 'netmap.reaches', 'text-ok-fg'], ['no', 'netmap.doesNotReach', 'text-bad-fg']] as const).map(([kind, key, tone]) => {
                const items = list(kind);
                return (
                  <div key={kind}>
                    <h3 className={clsx('m-0 mb-1 text-sm font-semibold', tone)}>{t(key)}: {items.length}</h3>
                    <ul className="m-0 p-0 list-none divide-y divide-line3">
                      {items.map((vm) => (
                        <li key={vm.id} className="flex justify-between gap-3 py-2 text-sm">
                          <span className="font-medium min-w-0 break-words">{title(vm)}</span>
                          <span className="text-on-surface-variant text-right">{kind === 'yes' ? t('netmap.sameNode') : where(vm)}</span>
                        </li>
                      ))}
                    </ul>
                  </div>
                );
              }) : <p className="m-0 text-on-surface-variant text-sm leading-[21px]">{t(`${noNode(current)}Hint`)}</p>}
              <Link to={`/vms/${encodeURIComponent(current.name)}`} className={toolbarBtnClass}>{t('netmap.openVm')}</Link>
            </div>
          </SurfaceCard>
        </div>
      </>
    );
  }

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title={t('nav.networkMap')} subtitle={t('netmap.subtitle')}
        actions={<RefreshButton isFetching={vmQuery.isRefetching || netQuery.isRefetching} dataUpdatedAt={vmQuery.dataUpdatedAt} onRefresh={() => { void vmQuery.refetch(); void netQuery.refetch(); }} />} />
      {body}
    </div>
  );
}
