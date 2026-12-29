import { useQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { listNodes, listServiceOfferings } from '../lib/platform-api';
import type { NodeCapacity } from '../lib/platform-api';
import { vmsThatFit } from '../lib/node-capacity';
import { fmtMem } from '../lib/vm-display';
import { queryKeys } from '../lib/query-keys';
import { useAppSelector } from '../store/hooks';
import { selectIsRoot } from '../store/authSlice';
import { useI18n, type TranslationKey } from '../lib/i18n';
import { RefreshButton } from '../components/RefreshButton';
import { StatusBadge, type StatusTone } from '../components/StatusBadge';
import {
  InfoBanner, PageHeader, PageTable, PageTableBody, PageTableHead, PageTableRow, PageTableTd, PageTableTh, SurfaceCard, TableMessageRow,
} from '../components/shell';

const GiB = 1024 ** 3;

const BLOCKER: Record<string, { label: TranslationKey; tone: StatusTone }> = {
  not_ready: { label: 'nodes.notReady', tone: 'bad' },
  disk_pressure: { label: 'nodes.diskPressure', tone: 'bad' },
  memory_pressure: { label: 'nodes.memoryPressure', tone: 'bad' },
  pid_pressure: { label: 'nodes.pidPressure', tone: 'bad' },
  cordoned: { label: 'nodes.cordoned', tone: 'warn' },
  tainted: { label: 'nodes.tainted', tone: 'off' },
  no_kubevirt: { label: 'nodes.noKubevirt', tone: 'off' },
};

function Reserved({ label, used, total, unit }: { label: string; used: number; total: number; unit?: string }) {
  const { t } = useI18n();
  const pct = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
  const fmt = (v: number) => (Number.isInteger(v) ? String(v) : v.toFixed(1));
  return (
    <div className="flex flex-col gap-2">
      <span>
        <span className="font-mono">{fmt(used)}</span>{' '}
        <span className="text-on-surface-variant">{t('nodes.of')} {fmt(total)}{unit && ` ${unit}`}</span>
      </span>
      <div role="progressbar" aria-label={label} aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100} className="h-1.5 rounded-full bg-track">
        <div className={clsx('h-full rounded-full', pct >= 90 ? 'bg-bad-fg' : pct >= 75 ? 'bg-warn-fg' : 'bg-accent')} style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

export function Nodes() {
  const { t } = useI18n();
  const isRoot = useAppSelector(selectIsRoot);
  const nodeQuery = useQuery({ queryKey: queryKeys.nodes, queryFn: listNodes, enabled: isRoot, refetchInterval: 30_000 });
  const { data: offeringData, error: offeringError } = useQuery({ queryKey: queryKeys.offerings, queryFn: listServiceOfferings, enabled: isRoot });

  if (!isRoot) return <div className="text-center py-16 text-on-surface-variant">{t('nodes.rootOnly')}</div>;

  const nodes = nodeQuery.data?.nodes ?? [];
  const offerings = [...(offeringData?.service_offerings ?? [])].sort((a, b) => a.memory_mi - b.memory_mi || a.cpu - b.cpu);
  const accepting = nodes.filter((n) => !n.blocker).length;
  const underPressure = nodes.filter((n) => n.blocker?.endsWith('_pressure'));
  const nowhere = nodes.length > 0 ? offerings.filter((o) => nodes.every((n) => vmsThatFit(n, o) === 0)) : [];
  const badge = (n: NodeCapacity) => {
    const b = n.blocker ? BLOCKER[n.blocker] ?? { label: 'nodes.notReady', tone: 'bad' } : { label: 'nodes.accepts', tone: 'ok' };
    return <StatusBadge status={n.blocker ?? 'accepts'} tone={b.tone as StatusTone} label={t(b.label as TranslationKey)} />;
  };
  const message = nodeQuery.isLoading ? t('common.loading') : nodeQuery.error ? (nodeQuery.error as Error).message : t('nodes.empty');

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title={t('nav.nodes')} subtitle={t('nodes.subtitle')}
        status={nodes.length > 0 && (
          <StatusBadge status="nodes" tone={accepting === 0 ? 'bad' : 'info'}
            label={t('nodes.accepting').replace('{n}', String(accepting)).replace('{total}', String(nodes.length))} />
        )}
        actions={<RefreshButton isFetching={nodeQuery.isRefetching} dataUpdatedAt={nodeQuery.dataUpdatedAt} onRefresh={() => void nodeQuery.refetch()} />} />

      {/* The tables below keep the last answer. */}
      {[nodes.length > 0 && nodeQuery.error, offeringError].map((err) => err && (
        <InfoBanner key={err.message} variant="warning"><span role="alert">{t('nodes.refreshFailed')} {err.message}</span></InfoBanner>
      ))}
      {underPressure.length > 0 && (
        <InfoBanner variant="warning">
          <strong className="font-semibold">{t('nodes.pressure').replace('{names}', underPressure.map((n) => n.name).join(', '))}</strong> {t('nodes.pressureHint')}
        </InfoBanner>
      )}

      <SurfaceCard title={t('nodes.reservedTitle')} padding="none">
        <p className="m-0 px-5 pb-4 text-on-surface-variant text-sm">{t('nodes.reservedHint')}</p>
        <PageTable minWidth={760}>
          <PageTableHead>
            <PageTableTh>{t('nodes.node')}</PageTableTh>
            <PageTableTh>{t('nodes.cpu')}</PageTableTh>
            <PageTableTh>{t('nodes.memory')}</PageTableTh>
            <PageTableTh>{t('nodes.pods')}</PageTableTh>
            <PageTableTh>{t('nodes.vms')}</PageTableTh>
          </PageTableHead>
          <PageTableBody>
            {nodes.length === 0 && <TableMessageRow cols={5}>{message}</TableMessageRow>}
            {nodes.map((n) => (
              <PageTableRow key={n.name}>
                <PageTableTd>
                  <span className="flex flex-col items-start gap-1.5"><span className="font-mono font-medium">{n.name}</span>{badge(n)}</span>
                </PageTableTd>
                <PageTableTd><Reserved label={t('nodes.cpu')} used={n.cpu_reserved_millicores / 1000} total={n.cpu_allocatable_millicores / 1000} /></PageTableTd>
                <PageTableTd><Reserved label={t('nodes.memory')} used={n.memory_reserved_bytes / GiB} total={n.memory_allocatable_bytes / GiB} unit="GiB" /></PageTableTd>
                <PageTableTd><Reserved label={t('nodes.pods')} used={n.pods} total={n.pods_allocatable} /></PageTableTd>
                <PageTableTd mono>{n.vms}</PageTableTd>
              </PageTableRow>
            ))}
          </PageTableBody>
        </PageTable>
      </SurfaceCard>

      {nodes.length > 0 && offerings.length > 0 && (
        <SurfaceCard title={t('nodes.fitTitle')} padding="none">
          <p className="m-0 px-5 pb-4 text-on-surface-variant text-sm">{t('nodes.fitHint')}</p>
          <PageTable minWidth={200 + offerings.length * 140}>
            <PageTableHead>
              <PageTableTh>{t('nodes.node')}</PageTableTh>
              {offerings.map((o) => (
                <PageTableTh key={o.id}>
                  <span className="block text-on-surface">{o.display_name || o.name}</span>
                  <span className="block font-normal">{o.cpu} vCPU, {fmtMem(o.memory_mi)}{o.dedicated_cpu && `, ${t('nodes.dedicated')}`}</span>
                </PageTableTh>
              ))}
            </PageTableHead>
            <PageTableBody>
              {nodes.map((n) => (
                <PageTableRow key={n.name}>
                  <PageTableTd mono className="font-medium whitespace-nowrap">{n.name}</PageTableTd>
                  {offerings.map((o) => {
                    const fit = vmsThatFit(n, o);
                    return <PageTableTd key={o.id} mono className={clsx('!text-lg', fit === 0 && 'text-on-surface-variant')}>{fit}</PageTableTd>;
                  })}
                </PageTableRow>
              ))}
            </PageTableBody>
          </PageTable>
          {nowhere.length > 0 && (
            <p className="m-0 px-5 py-3.5 border-t border-card-border text-sm font-medium text-warn-fg">
              {t('nodes.nowhere').replace('{names}', nowhere.map((o) => o.display_name || o.name).join(', '))}
            </p>
          )}
        </SurfaceCard>
      )}
    </div>
  );
}
