import { formatInTimeZone } from 'date-fns-tz';
import type { CorrectionHistoryItem } from '../../types';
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
          const changed = item.changes.filter((change) => change.old_cents !== change.new_cents);
          return (
            <li key={`${item.recorded_at}-${index}`} className="rounded-lg border border-slate-200 bg-white p-3 text-xs text-slate-600">
              <p className="text-slate-800">
                <span className="font-semibold">{item.action === 'amended' ? 'Amended' : 'Reversed'}</span>
                {' '}on {formatInTimeZone(item.recorded_at, 'Australia/Sydney', 'd MMM yyyy')} by {item.actor_name}.
                {' '}<span className="break-words">Reason: {item.reason}</span>
              </p>
              <p className="mt-1 tabular-nums">Total {formatCents(item.old_total_cents)} → {formatCents(item.new_total_cents ?? 0)}</p>
              {changed.length > 0 && <p className="mt-1 break-words tabular-nums">
                {changed.map((change) => `${change.member_name} ${formatCents(change.old_cents)} → ${formatCents(change.new_cents)}`).join(' · ')}
              </p>}
            </li>
          );
        })}
      </ol>
    </section>
  );
}
