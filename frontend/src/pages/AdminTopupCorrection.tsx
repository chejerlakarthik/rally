import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { api } from '../services/api';
import { assistantError } from '../components/assistant/errors';
import AmendChanges from '../components/money/AmendChanges';
import { centsToInput, formatCents, parseDollarsToCents } from '../components/money/format';
import { REASON_MAX, reasonError, useRequestId } from '../components/money/correction';
import type { AmendPreview, AmendRequest, AmendSeed, AdminMember } from '../types';

export default function AdminTopupCorrection({ seed, reverse }: {
  seed: AmendSeed & { topup: NonNullable<AmendSeed['topup']> };
  reverse: boolean;
}) {
  const original = seed.topup.input;
  const [userId, setUserId] = useState(original.user_id);
  const [amount, setAmount] = useState(centsToInput(original.amount_cents));
  const [date, setDate] = useState(original.occurred_on);
  const [description, setDescription] = useState(original.description);
  const [reason, setReason] = useState('');
  const [members, setMembers] = useState<AdminMember[]>([]);
  const [memberListError, setMemberListError] = useState(false);
  const [memberListRetry, setMemberListRetry] = useState(0);
  const [preview, setPreview] = useState<AmendPreview | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const locked = useRef(false);
  const navigate = useNavigate();
  const requestIdFor = useRequestId();
  const ledger = '/money?tab=ledger';

  useEffect(() => {
    if (reverse) return;
    let active = true;
    api.adminListMembers().then((list) => {
      if (!active) return;
      setMembers(list.filter((member) => member.membership_status === 'approved'));
      setMemberListError(false);
    }).catch(() => { if (active) setMemberListError(true); });
    return () => { active = false; };
  }, [reverse, memberListRetry]);

  const invalidate = () => { setPreview(null); setError(''); };
  const amountCents = parseDollarsToCents(amount);
  const valid = !!userId && !!date && Number.isSafeInteger(amountCents) && amountCents > 0;
  const input: AmendRequest = reverse ? { topup_reversal: true } : {
    topup: { user_id: userId, amount_cents: amountCents, occurred_on: date, description: description.trim() },
  };

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (locked.current) return;
    if (preview) {
      const message = reasonError(reason);
      if (message) { setError(message); return; }
    } else if (!reverse && !valid) {
      setError('Choose a member, amount and date.');
      return;
    }

    locked.current = true;
    setBusy(true);
    setError('');
    try {
      if (!preview) {
        setPreview(await api.previewAmend(seed.transaction_id, input));
        return;
      }
      const correction = { reason: reason.trim(), expected_fingerprint: preview.fingerprint };
      const requestId = requestIdFor({ input, ...correction });
      if (reverse) {
        await api.reverseTransaction(seed.transaction_id, { ...correction, request_id: requestId });
      } else {
        await api.amendTransaction(seed.transaction_id, { ...input, ...correction, request_id: requestId });
      }
      window.dispatchEvent(new Event('rally:balances-changed'));
      navigate(ledger);
    } catch (err) {
      if ((err as { response?: { data?: { code?: string } } })?.response?.data?.code === 'stale_preview') {
        setPreview(null);
        setError('The balances changed. Review the new figures before confirming.');
      } else {
        setError(assistantError(err, 'Could not complete the top-up correction. Try again.'));
      }
    } finally {
      locked.current = false;
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="card mx-auto max-w-2xl space-y-4 p-5">
      <h1 className="text-xl font-semibold">{reverse ? 'Reverse a top-up' : 'Amend a top-up'}</h1>
      <p className="text-sm text-slate-600">{seed.topup.member_name} · {formatCents(original.amount_cents)} · {original.occurred_on}</p>
      {reverse ? <p className="text-sm text-slate-600">Review the change to the member and club bank balances before reversing the recorded payment.</p> : (
        <fieldset disabled={busy} className="space-y-3">
          <div><label className="label" htmlFor="correction-member">Member</label>
            <select className="input" id="correction-member" value={userId} onChange={(event) => { setUserId(event.target.value); invalidate(); }}>
              {!members.some((member) => member.id === original.user_id) && <option value={original.user_id}>{seed.topup.member_name} (original recipient)</option>}
              {members.map((member) => <option key={member.id} value={member.id}>{member.name}</option>)}
            </select>
            {memberListError && <button type="button" className="mt-1 text-sm underline" onClick={() => setMemberListRetry((value) => value + 1)}>Retry loading members</button>}
          </div>
          <div><label className="label" htmlFor="correction-amount">Amount</label>
            <input className="input" id="correction-amount" inputMode="decimal" value={amount} onChange={(event) => { setAmount(event.target.value); invalidate(); }} />
          </div>
          <div><label className="label" htmlFor="correction-date">Date (Sydney)</label>
            <input className="input" id="correction-date" type="date" value={date} onChange={(event) => { setDate(event.target.value); invalidate(); }} />
          </div>
          <div><label className="label" htmlFor="correction-note">Note</label>
            <input className="input" id="correction-note" value={description} maxLength={1000} onChange={(event) => { setDescription(event.target.value); invalidate(); }} />
          </div>
        </fieldset>
      )}
      {preview && (
        <>
          <AmendChanges preview={preview} noun="top-up" assets={['bank']} />
          <div>
            <h2 className="mb-2 font-medium">Member balances</h2>
            <dl className="space-y-1 text-sm">
              {preview.topup_balances?.map((balance) => (
                <div className="flex flex-wrap justify-between gap-2" key={balance.user_id}>
                  <dt>{balance.member_name}</dt>
                  <dd className={balance.after_cents < 0 ? 'text-red-700' : undefined}>
                    {formatCents(balance.before_cents)} → {formatCents(balance.after_cents)}
                  </dd>
                </div>
              ))}
            </dl>
          </div>
          <div><label className="label" htmlFor="correction-reason">Reason (required)</label>
            <textarea className="input" id="correction-reason" maxLength={REASON_MAX} value={reason} disabled={busy} onChange={(event) => setReason(event.target.value)} />
          </div>
        </>
      )}
      {error && <p role="alert" className="text-sm text-red-700">{error}</p>}
      <div className="flex flex-wrap gap-2">
        <button type="submit" className="btn-primary" disabled={busy || (!reverse && !valid)}>
          {busy ? 'Working…' : preview ? (reverse ? 'Confirm reversal' : 'Confirm amendment') : 'Review changes'}
        </button>
        <Link className="btn-outline" to={ledger}>Back to ledger</Link>
      </div>
    </form>
  );
}
