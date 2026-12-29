import { useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { createLBListener, listVMs, registerTarget } from '../lib/platform-api';
import type { LoadBalancer, PlatformVM, TargetGroup } from '../lib/platform-api';
import { createGroupWithVMs, LB_NAME_MAX, LB_NAME_PATTERN, vmTargetIP } from '../lib/load-balancers';
import { isVmRunning } from '../lib/vm-display';
import { queryKeys } from '../lib/query-keys';
import { useI18n } from '../lib/i18n';
import { Modal } from './Modal';
import { formInputClass, formLabelClass, formSelectClass } from './shell';

export function useInvalidateLoadBalancers() {
  const queryClient = useQueryClient();
  return () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.loadBalancers });
    void queryClient.invalidateQueries({ queryKey: queryKeys.targetGroups });
  };
}

/** Checkbox list of VMs. A VM that is not running, or has no IP, cannot receive traffic. */
export function VMPicker({ selected, onChange, exclude = [] }: {
  selected: string[];
  onChange: (ids: string[]) => void;
  exclude?: string[];
}) {
  const { t } = useI18n();
  const { data, isLoading, error } = useQuery({ queryKey: queryKeys.vms, queryFn: listVMs });
  const vms = (data?.vms ?? []).filter((vm) => !exclude.includes(vm.id));

  if (isLoading) return <p className="m-0 px-5 py-4 text-on-surface-variant">{t('common.loading')}</p>;
  if (error) return <p className="m-0 px-5 py-4 text-error">{(error as Error).message}</p>;
  if (vms.length === 0) return <p className="m-0 px-5 py-4 text-on-surface-variant">{t('lb.noVmsToPick')}</p>;

  const hint = (vm: PlatformVM) =>
    !isVmRunning(vm.state) ? t('lb.vmNotRunning') : vmTargetIP(vm) || t('lb.vmNoIp');

  return (
    <div className="max-h-[420px] overflow-y-auto divide-y divide-line3">
      {vms.map((vm) => {
        const on = selected.includes(vm.id);
        // A picked VM that stops can still be unpicked.
        const disabled = !on && (!isVmRunning(vm.state) || !vmTargetIP(vm));
        return (
          <label
            key={vm.id}
            className={clsx('flex items-center gap-3.5 px-5 py-3', disabled ? 'cursor-not-allowed' : 'cursor-pointer', on && 'bg-accent-soft')}
          >
            <input
              type="checkbox"
              checked={on}
              disabled={disabled}
              onChange={() => onChange(vms.map((v) => v.id).filter((id) => (id === vm.id ? !on : selected.includes(id))))}
              className="w-[18px] h-[18px] shrink-0 accent-[#2563EB] dark:[color-scheme:dark]"
            />
            <span className="flex-1 min-w-0 flex flex-col gap-0.5">
              <span className={clsx('font-medium break-words', disabled ? 'text-on-surface-variant' : 'text-on-surface')}>
                {vm.display_name || vm.name}
              </span>
              <span className="text-[13px] text-on-surface-variant">{hint(vm)}</span>
            </span>
            {!disabled && vm.host_name && <span className="text-[13px] text-on-surface-variant">{vm.host_name}</span>}
          </label>
        );
      })}
    </div>
  );
}

/** core#299: traffic from outside the node that runs the VM does not reach a tenant network. */
export function NodeLocalNotice({ className }: { className?: string }) {
  const { t } = useI18n();
  return (
    <div className={clsx('rounded-[10px] bg-warn-bg px-4 py-3.5 text-sm leading-[21px] text-on-surface', className)}>
      <strong className="font-semibold text-warn-fg">{t('lb.nodeLocalTitle')}</strong> {t('lb.nodeLocalBody')}{' '}
      <a href="https://github.com/virtfoundry/core/issues/299" target="_blank" rel="noreferrer" className="text-link underline">
        {t('lb.nodeLocalLink')}
      </a>
    </div>
  );
}

function PortField({ id, label, hint, value, onChange }: {
  id: string; label: string; hint?: string; value: string; onChange: (v: string) => void;
}) {
  return (
    <div>
      <label htmlFor={id} className={formLabelClass}>{label}</label>
      <input
        id={id} type="number" required min={1} max={65535} step={1} inputMode="numeric"
        value={value} onChange={(e) => onChange(e.target.value)} className={formInputClass}
      />
      {hint && <p className="mt-1.5 mb-0 text-[13px] text-on-surface-variant">{hint}</p>}
    </div>
  );
}

function NameField({ id, value, onChange }: { id: string; value: string; onChange: (v: string) => void }) {
  const { t } = useI18n();
  return (
    <div>
      <label htmlFor={id} className={formLabelClass}>{t('common.name')}</label>
      <input
        id={id} required maxLength={LB_NAME_MAX} pattern={LB_NAME_PATTERN} title={t('lb.nameHint')}
        value={value} onChange={(e) => onChange(e.target.value)} className={formInputClass} autoComplete="off" spellCheck={false}
      />
      <p className="mt-1.5 mb-0 text-[13px] text-on-surface-variant">{t('lb.nameHint')}</p>
    </div>
  );
}

export { NameField, PortField };

function ModalActions({ onClose, pending, disabled, label, error }: {
  onClose: () => void; pending: boolean; disabled?: boolean; label: string; error: Error | null;
}) {
  const { t } = useI18n();
  return (
    <>
      {error && <p role="alert" className="m-0 text-error text-sm">{error.message}</p>}
      <div className="flex justify-end gap-3 pt-2">
        <button type="button" onClick={onClose} className="btn-secondary">{t('common.cancel')}</button>
        <button type="submit" disabled={pending || disabled} className="btn-primary">{label}</button>
      </div>
    </>
  );
}

/** Mount only while open, so each opening starts clean. */
export function NewGroupModal({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const invalidate = useInvalidateLoadBalancers();
  const [name, setName] = useState('');
  const [port, setPort] = useState('');
  const [vmIds, setVmIds] = useState<string[]>([]);
  const create = useMutation({
    mutationFn: () => createGroupWithVMs({ name, port: Number(port), vmIds }),
    onSuccess: onClose,
    onSettled: invalidate,
  });
  const submit = (e: FormEvent) => { e.preventDefault(); create.mutate(); };

  return (
    <Modal isOpen onClose={onClose} title={t('lb.newGroup')}>
      <form onSubmit={submit} className="space-y-4">
        <div className="grid sm:grid-cols-2 gap-4">
          <NameField id="group-name" value={name} onChange={setName} />
          <PortField id="group-port" label={t('lb.targetPort')} hint={t('lb.targetPortHint')} value={port} onChange={setPort} />
        </div>
        <fieldset className="m-0 p-0 border-0">
          <legend className={formLabelClass}>{t('lb.vmsReceiving')}</legend>
          <div className="border border-card-border rounded-lg overflow-hidden"><VMPicker selected={vmIds} onChange={setVmIds} /></div>
        </fieldset>
        <ModalActions onClose={onClose} pending={create.isPending} label={t('lb.createGroup')} error={create.error} />
      </form>
    </Modal>
  );
}

export function RegisterVMsModal({ group, onClose }: { group: TargetGroup; onClose: () => void }) {
  const { t } = useI18n();
  const invalidate = useInvalidateLoadBalancers();
  const [vmIds, setVmIds] = useState<string[]>([]);
  const register = useMutation({
    mutationFn: async () => {
      for (const id of vmIds) await registerTarget(group.id, id);
    },
    onSuccess: onClose,
    onSettled: invalidate,
  });
  const submit = (e: FormEvent) => { e.preventDefault(); register.mutate(); };

  return (
    <Modal isOpen onClose={onClose} title={t('lb.registerIn').replace('{group}', group.name)}>
      <form onSubmit={submit} className="space-y-4">
        <div className="border border-card-border rounded-lg overflow-hidden">
          <VMPicker selected={vmIds} onChange={setVmIds} exclude={(group.targets ?? []).map((x) => x.vm_id)} />
        </div>
        <ModalActions onClose={onClose} pending={register.isPending} disabled={vmIds.length === 0} label={t('lb.registerVm')} error={register.error} />
      </form>
    </Modal>
  );
}

export function OpenPortModal({ lb, groups, onClose }: { lb: LoadBalancer; groups: TargetGroup[]; onClose: () => void }) {
  const { t } = useI18n();
  const invalidate = useInvalidateLoadBalancers();
  const [port, setPort] = useState('');
  const [groupId, setGroupId] = useState('');
  const taken = (lb.listeners ?? []).some((l) => l.port === Number(port) && l.protocol === 'tcp');
  const open = useMutation({
    mutationFn: () => createLBListener(lb.id, { port: Number(port), target_group_id: groupId }),
    onSuccess: onClose,
    onSettled: invalidate,
  });
  const submit = (e: FormEvent) => { e.preventDefault(); open.mutate(); };

  return (
    <Modal isOpen onClose={onClose} title={t('lb.openPort')}>
      <form onSubmit={submit} className="space-y-4">
        <PortField id="listener-port" label={t('lb.publicPort')} hint={t('lb.tcpOnly')} value={port} onChange={setPort} />
        {taken && <p role="alert" className="m-0 text-error text-sm">{t('lb.portTaken')}</p>}
        <div>
          <label htmlFor="listener-group" className={formLabelClass}>{t('lb.targetGroup')}</label>
          <select id="listener-group" required value={groupId} onChange={(e) => setGroupId(e.target.value)} className={formSelectClass}>
            <option value="">{t('common.select')}</option>
            {groups.filter((g) => g.protocol === 'tcp').map((g) => <option key={g.id} value={g.id}>{`${g.name} (TCP ${g.port})`}</option>)}
          </select>
          {groups.length === 0 && <p className="mt-1.5 mb-0 text-[13px] text-on-surface-variant">{t('lb.noGroupsYet')}</p>}
        </div>
        <ModalActions onClose={onClose} pending={open.isPending} disabled={taken} label={t('lb.openPort')} error={open.error} />
      </form>
    </Modal>
  );
}
