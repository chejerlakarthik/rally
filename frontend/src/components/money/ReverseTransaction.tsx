import { useId, useRef, useState } from 'react';
import { Loader2, RotateCcw } from 'lucide-react';
import type { CorrectionRequest } from '../../types';
import { assistantError } from '../assistant/errors';
import { REASON_MAX, reasonError, useRequestId } from './correction';

/**
 * Admin action that reverses a whole transaction: a shared expense or a session
 * settlement. The ledger is append-only, so this posts the exact inverse. It
 * asks first and requires a reason, because every member involved is notified
 * and the reason is shown in the ledger.
 */
export default function ReverseTransaction({ name, noun, consequence, reverse, onReversed, buttonClassName }: {
  /** What is being reversed, for labels: "Team dinner". */
  name: string;
  /** "expense" or "settlement", for the confirm button. */
  noun: string;
  consequence: string;
  reverse: (body: CorrectionRequest) => Promise<unknown>;
  onReversed: () => void;
  buttonClassName?: string;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const locked = useRef(false);
  const requestIdFor = useRequestId();

  const submit = async () => {
    if (locked.current) return;
    const invalid = reasonError(reason);
    if (invalid) { setError(invalid); return; }
    const trimmed = reason.trim();
    locked.current = true; setBusy(true); setError('');
    try {
      await reverse({ reason: trimmed, request_id: requestIdFor(trimmed) });
      setOpen(false); setReason('');
      onReversed();
    } catch (err) {
      setError(assistantError(err, `Could not reverse the ${noun}. Check your connection, then try again.`));
    } finally { locked.current = false; setBusy(false); }
  };

  if (!open) return <button type="button" className={buttonClassName ?? 'inline-flex min-h-11 items-center gap-1.5 text-xs font-medium text-slate-600 underline sm:min-h-0'}
    aria-label={`Reverse ${name}`} onClick={() => setOpen(true)}>
    <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />Reverse
  </button>;

  return <div role="group" aria-labelledby={`${id}-title`} className="mt-3 w-full space-y-3 rounded-xl border border-amber-200 bg-amber-50 p-3 text-sm">
    <p id={`${id}-title`} className="font-semibold text-amber-950">Reverse {name}?</p>
    <p className="text-amber-900">{consequence}</p>
    <div>
      <label className="label" htmlFor={`${id}-reason`}>Reason (required)</label>
      <textarea id={`${id}-reason`} className="input min-h-20" rows={3} maxLength={REASON_MAX} value={reason} disabled={busy}
        aria-invalid={!!error} aria-describedby={`${id}-help`} placeholder="Recorded twice by mistake"
        onChange={(event) => { setReason(event.target.value); setError(''); }} />
      <p id={`${id}-help`} className="mt-1 text-xs text-amber-900">Shown in the ledger beside the entry. {reason.trim().length}/{REASON_MAX.toLocaleString('en-AU')}</p>
    </div>
    {error && <p role="alert" className="text-red-800">{error}</p>}
    <div className="flex flex-wrap gap-2">
      <button type="button" className="btn-danger min-h-11 gap-2" disabled={busy} onClick={() => void submit()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? 'Reversing…' : `Reverse ${noun}`}</button>
      <button type="button" className="btn-outline min-h-11" disabled={busy} onClick={() => { setOpen(false); setError(''); }}>Cancel</button>
    </div>
  </div>;
}
