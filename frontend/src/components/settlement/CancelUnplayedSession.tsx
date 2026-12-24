import { useId, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { api } from '../../services/api';
import { assistantError } from '../assistant/errors';

export function CancelledSessionNotice({ sessionId }: { sessionId: string }) {
  return <div role="status" className="card p-5 space-y-3">
    <h2 className="font-semibold text-slate-950">Session cancelled</h2>
    <p className="text-sm text-slate-600">No settlement required. This session is excluded from pending expenses.</p>
    <div className="flex flex-wrap gap-3"><Link className="btn-primary" to="/dashboard">Back to Home</Link><Link className="btn-outline" to={`/sessions/${sessionId}`}>View session</Link></div>
  </div>;
}

export default function CancelUnplayedSession({ sessionId, title, disabled, onReviewChange, onCancelled }: {
  sessionId: string;
  title?: string;
  disabled?: boolean;
  onReviewChange: (open: boolean) => void;
  onCancelled: () => void;
}) {
  const [reviewing, setReviewing] = useState(false);
  const [reason, setReason] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const locked = useRef(false);
  const reasonId = useId();
  const trigger = useRef<HTMLButtonElement>(null);

  const confirm = async () => {
    if (locked.current || disabled) return;
    locked.current = true; setSaving(true); setError('');
    try {
      await api.cancelUnplayedSession(sessionId, reason.trim());
      onCancelled();
    } catch (err) {
      setError(assistantError(err, 'Could not confirm cancellation. Try again.'));
    } finally { locked.current = false; setSaving(false); }
  };

  return <section id="cancel-session" aria-label="Cancel an unplayed session" className="rounded-xl border border-slate-200 bg-white p-5 space-y-3">
    {reviewing ? <>
      <h2 className="font-semibold text-slate-950">Mark {title ? `“${title}”` : 'this session'} as cancelled?</h2>
      <p className="text-sm text-slate-600">Confirm that this session was not played and has no expenses to record. It will leave pending expenses and appear as Cancelled in history. RSVPs stay on record. No charges will be created, no stock will be used and no notifications will be sent.</p>
      <label className="label" htmlFor={reasonId}>Cancellation reason (optional)</label>
      <textarea autoFocus id={reasonId} className="input" maxLength={1000} value={reason} disabled={saving} onChange={event => setReason(event.target.value)} />
      {error && <p role="alert" className="text-sm text-red-700">{error}</p>}
      <div className="flex flex-wrap gap-3">
        <button type="button" className="btn-primary" disabled={saving || disabled} onClick={() => void confirm()}>{saving ? 'Marking as cancelled…' : 'Confirm cancellation'}</button>
        <button type="button" className="btn-outline" disabled={saving} onClick={() => { setReviewing(false); setError(''); onReviewChange(false); requestAnimationFrame(() => trigger.current?.focus()); }}>Keep expense form</button>
      </div>
    </> : <>
      <p className="text-sm text-slate-600">Session wasn’t played and there are no expenses?</p>
      <button ref={trigger} type="button" className="btn-outline" disabled={disabled} onClick={() => { setReviewing(true); onReviewChange(true); }}>Session wasn’t played — mark as cancelled</button>
    </>}
  </section>;
}
