import { formatInTimeZone } from 'date-fns-tz';
import type { CorrectionHistoryItem } from '../../types';
import { memberChanged, paidChanged } from './correction-change';
import { formatCents } from './format';

/**
 * The amends and reversal of one chain, newest first. Each item names who did
 * it, when and why, then the total and each changed member's amount.
 */
export default function CorrectionHistory({ history, className = '' }: { history?: CorrectionHistoryItem[]; className?: string }) {
  if (!history?.length) return null;
  const items = [...history].sort((a, b) => Date.parse(b.recorded_at) - Date.parse(a.recorded_at));
  return (
    <section aria-label="History" className={`space-y-2 ${className}`}>
      <h4 className="text-xs font-semibold uppercase tracking-wide text-slate-500">History</h4>
      <ol className="space-y-3">
        {items.map((item, index) => {
          const changed = item.changes.filter(memberChanged);
          return (
            <li key={`${item.recorded_at}-${index}`} className="rounded-lg border border-slate-200 bg-white p-3 text-xs text-slate-600">
              <p className="text-slate-800">
                <span className="font-semibold">{item.action === 'amended' ? 'Amended' : 'Reversed'}</span>
                {' '}on {formatInTimeZone(item.recorded_at, 'Australia/Sydney', 'd MMM yyyy')} by {item.actor_name}.
                {' '}<span className="break-words">Reason: {item.reason}</span>
              </p>
              <p className="mt-1 tabular-nums">Total {formatCents(item.old_total_cents)} → {formatCents(item.new_total_cents ?? 0)}</p>
              {item.topup_before && (
                <p className="mt-1 break-words">
                  {formatInTimeZone(item.topup_before.occurred_at, 'Australia/Sydney', 'd MMM yyyy')}
                  {item.topup_before.description && ` · ${item.topup_before.description}`}
                  {item.topup_after && <>
                    {' → '}{formatInTimeZone(item.topup_after.occurred_at, 'Australia/Sydney', 'd MMM yyyy')}
                    {item.topup_after.description && ` · ${item.topup_after.description}`}
                  </>}
                </p>
              )}
              {changed.length > 0 && <p className="mt-1 break-words tabular-nums">
                {changed.map((change) => {
                  const share = `${change.member_name} ${formatCents(change.old_cents)} → ${formatCents(change.new_cents)}`;
                  return paidChanged(change)
                    ? `${share} (paid ${formatCents(change.old_paid_cents ?? 0)} → ${formatCents(change.new_paid_cents ?? 0)})`
                    : share;
                }).join(' · ')}
              </p>}
            </li>
          );
        })}
      </ol>
    </section>
  );
}
