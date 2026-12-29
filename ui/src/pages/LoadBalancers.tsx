import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { Plus, Trash2 } from 'lucide-react';
import { deleteLoadBalancer, deleteTargetGroup, listLoadBalancers, listTargetGroups, listVMs } from '../lib/platform-api';
import type { LoadBalancer, TargetGroup } from '../lib/platform-api';
import { lbAddress, lbPollInterval, vmIdsBehind } from '../lib/load-balancers';
import { queryKeys } from '../lib/query-keys';
import { useNeedsTenant } from '../store/hooks';
import { useI18n } from '../lib/i18n';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { NewGroupModal, RegisterVMsModal, useInvalidateLoadBalancers } from '../components/LoadBalancerForms';
import { OverflowMenu } from '../components/OverflowMenu';
import { RefreshButton } from '../components/RefreshButton';
import { StatusBadge } from '../components/StatusBadge';
import {
  PageHeader, SurfaceCard, TenantRequiredNotice, TableMessageRow, TablePager, usePagination,
  PageTable, PageTableHead, PageTableTh, PageTableBody, PageTableRow, PageTableTd, toolbarBtnClass,
} from '../components/shell';

export function LBStatus({ lb }: { lb: LoadBalancer }) {
  const { t } = useI18n();
  if (!lb.listeners?.length) return <StatusBadge status="no-port" tone="off" label={t('lb.noPort')} />;
  return <StatusBadge status={lb.state} />;
}

export function LoadBalancers() {
  const { t } = useI18n();
  const needsTenant = useNeedsTenant();
  const invalidate = useInvalidateLoadBalancers();
  const [newGroup, setNewGroup] = useState(false);
  const [registerIn, setRegisterIn] = useState<TargetGroup | null>(null);
  const [deleting, setDeleting] = useState<{ kind: 'lb' | 'group'; id: string; name: string } | null>(null);

  const lbQuery = useQuery({
    queryKey: queryKeys.loadBalancers,
    queryFn: listLoadBalancers,
    enabled: !needsTenant,
    refetchInterval: (q) => lbPollInterval(q.state.data?.load_balancers),
  });
  const groupQuery = useQuery({ queryKey: queryKeys.targetGroups, queryFn: listTargetGroups, enabled: !needsTenant });
  const { data: vmData } = useQuery({ queryKey: queryKeys.vms, queryFn: listVMs, enabled: !needsTenant });

  const remove = useMutation({
    mutationFn: (d: NonNullable<typeof deleting>) => (d.kind === 'lb' ? deleteLoadBalancer(d.id) : deleteTargetGroup(d.id)),
    onSuccess: () => setDeleting(null),
    onSettled: invalidate,
  });

  const byName = (a: { name: string }, b: { name: string }) => a.name.localeCompare(b.name);
  const lbs = [...(lbQuery.data?.load_balancers ?? [])].sort(byName);
  const groups = [...(groupQuery.data?.target_groups ?? [])].sort(byName);
  const { rows: lbRows, pager: lbPager } = usePagination(lbs);
  const { rows: groupRows, pager: groupPager } = usePagination(groups);

  if (needsTenant) return <TenantRequiredNotice message={t('common.selectTenant')} />;

  const vmName = (id: string) => {
    const vm = vmData?.vms.find((v) => v.id === id);
    return vm ? vm.display_name || vm.name : t('lb.vmGone');
  };
  const usedBy = (g: TargetGroup) => lbs.filter((lb) => lb.listeners?.some((l) => l.target_group_id === g.id));

  const vmNames = (g: TargetGroup) => {
    // Without the VM list there are no names, only addresses.
    const names = (g.targets ?? []).map((x) => (vmData ? vmName(x.vm_id) : x.ip));
    if (names.length === 0) return <span className="font-medium text-warn-fg">{t('lb.noVm')}</span>;
    const more = names.length - 2;
    return names.slice(0, 2).join(', ') + (more > 0 ? ` ${t('lb.andMore').replace('{n}', String(more))}` : '');
  };

  const address = (lb: LoadBalancer) => {
    const ip = lbAddress(lb);
    if (ip) return <span className="font-mono">{ip}</span>;
    return <span className="text-on-surface-variant">{t(lb.listeners?.length ? 'lb.addressPending' : 'lb.addressAfterPort')}</span>;
  };

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        title={t('nav.loadBalancers')}
        subtitle={t('lb.subtitle')}
        actions={
          <>
            <RefreshButton
              onRefresh={() => { void lbQuery.refetch(); void groupQuery.refetch(); }}
              isFetching={lbQuery.isRefetching}
              dataUpdatedAt={lbQuery.dataUpdatedAt}
            />
            <Link to="/load-balancers/new" className="btn-primary"><Plus size={18} /> {t('lb.new')}</Link>
          </>
        }
      />

      <SurfaceCard padding="none" title={t('nav.loadBalancers')}>
        <PageTable minWidth={780}>
          <PageTableHead>
            <PageTableTh>{t('common.name')}</PageTableTh>
            <PageTableTh>{t('lb.publicIp')}</PageTableTh>
            <PageTableTh>{t('lb.openPorts')}</PageTableTh>
            <PageTableTh>{t('lb.vmsBehind')}</PageTableTh>
            <PageTableTh>{t('common.state')}</PageTableTh>
            <PageTableTh className="text-right">{t('common.actions')}</PageTableTh>
          </PageTableHead>
          <PageTableBody>
            {lbQuery.isLoading ? (
              <TableMessageRow cols={6}>{t('common.loading')}</TableMessageRow>
            ) : lbQuery.error ? (
              <TableMessageRow cols={6}><span className="text-error">{lbQuery.error.message}</span></TableMessageRow>
            ) : lbs.length === 0 ? (
              <TableMessageRow cols={6}>{t('lb.empty')}</TableMessageRow>
            ) : (
              lbRows.map((lb) => (
                <PageTableRow key={lb.id}>
                  <PageTableTd><Link to={`/load-balancers/${lb.id}`} className="font-medium hover:underline">{lb.name}</Link></PageTableTd>
                  <PageTableTd>{address(lb)}</PageTableTd>
                  <PageTableTd>
                    {lb.listeners?.length ? (
                      <div className="flex flex-wrap gap-1.5">
                        {[...lb.listeners].sort((a, b) => a.port - b.port).map((l) => (
                          <span key={l.id} className="font-mono text-[13px] px-2 py-0.5 rounded-md bg-off-bg text-off-fg">{l.port}</span>
                        ))}
                      </div>
                    ) : (
                      <Link to={`/load-balancers/${lb.id}`} className="text-link underline">{t('lb.openAPort')}</Link>
                    )}
                  </PageTableTd>
                  <PageTableTd>{vmIdsBehind(lb, groups).length}</PageTableTd>
                  <PageTableTd><LBStatus lb={lb} /></PageTableTd>
                  <PageTableTd className="text-right">
                    <OverflowMenu
                      variant="dots"
                      label={t('table.moreActions')}
                      items={[{
                        id: 'delete', label: t('common.delete'), icon: <Trash2 size={14} />, danger: true,
                        onSelect: () => { remove.reset(); setDeleting({ kind: 'lb', id: lb.id, name: lb.name }); },
                      }]}
                    />
                  </PageTableTd>
                </PageTableRow>
              ))
            )}
          </PageTableBody>
        </PageTable>
        <TablePager pager={lbPager} />
      </SurfaceCard>

      <SurfaceCard
        padding="none"
        title={t('lb.groups')}
        headerAction={<button type="button" onClick={() => setNewGroup(true)} className={toolbarBtnClass}>{t('lb.newGroup')}</button>}
      >
        <p className="m-0 px-5 pb-4 text-on-surface-variant">{t('lb.groupsHint')}</p>
        <PageTable minWidth={780}>
          <PageTableHead>
            <PageTableTh>{t('common.name')}</PageTableTh>
            <PageTableTh>{t('lb.targetPort')}</PageTableTh>
            <PageTableTh>{t('networks.vms')}</PageTableTh>
            <PageTableTh>{t('lb.usedBy')}</PageTableTh>
            <PageTableTh className="text-right">{t('common.actions')}</PageTableTh>
          </PageTableHead>
          <PageTableBody>
            {groupQuery.isLoading ? (
              <TableMessageRow cols={5}>{t('common.loading')}</TableMessageRow>
            ) : groupQuery.error ? (
              <TableMessageRow cols={5}><span className="text-error">{groupQuery.error.message}</span></TableMessageRow>
            ) : groups.length === 0 ? (
              <TableMessageRow cols={5}>{t('lb.groupsEmpty')}</TableMessageRow>
            ) : (
              groupRows.map((g) => {
                const users = usedBy(g);
                return (
                  <PageTableRow key={g.id}>
                    <PageTableTd className="font-medium">{g.name}</PageTableTd>
                    <PageTableTd mono>{`${g.protocol.toUpperCase()} ${g.port}`}</PageTableTd>
                    <PageTableTd>{vmNames(g)}</PageTableTd>
                    <PageTableTd>{users.map((lb) => lb.name).join(', ') || '—'}</PageTableTd>
                    <PageTableTd className="text-right">
                      <OverflowMenu
                        variant="dots"
                        label={t('table.moreActions')}
                        items={[
                          { id: 'register', label: t('lb.registerVm'), icon: <Plus size={14} />, onSelect: () => setRegisterIn(g) },
                          {
                            // Removing a group in use closes its ports, and the address goes with the last one.
                            id: 'delete', label: users.length ? t('lb.groupInUse') : t('common.delete'), icon: <Trash2 size={14} />,
                            danger: true, disabled: users.length > 0 || !lbQuery.isSuccess,
                            onSelect: () => { remove.reset(); setDeleting({ kind: 'group', id: g.id, name: g.name }); },
                          },
                        ]}
                      />
                    </PageTableTd>
                  </PageTableRow>
                );
              })
            )}
          </PageTableBody>
        </PageTable>
        <TablePager pager={groupPager} />
      </SurfaceCard>

      {newGroup && <NewGroupModal onClose={() => setNewGroup(false)} />}
      {registerIn && <RegisterVMsModal group={registerIn} onClose={() => setRegisterIn(null)} />}
      <ConfirmDialog
        open={!!deleting}
        onClose={() => setDeleting(null)}
        onConfirm={() => deleting && remove.mutate(deleting)}
        title={t(deleting?.kind === 'group' ? 'lb.deleteGroupTitle' : 'lb.deleteTitle')}
        message={t(deleting?.kind === 'group' ? 'common.confirmDeleteMessage' : 'lb.deleteMessage')}
        resourceName={deleting?.name}
        loading={remove.isPending}
        error={remove.error?.message}
      />
    </div>
  );
}
