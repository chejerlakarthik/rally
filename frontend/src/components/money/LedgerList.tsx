import { Split } from 'lucide-react';
import { Link } from 'react-router-dom';
import CorrectionHistory from './CorrectionHistory';
import { formatInTimeZone } from 'date-fns-tz';
import { formatCents } from './format';
import { CATEGORIES } from './categories';
import LedgerGroupRow from './LedgerGroupRow';
import type { LedgerActivityView } from '../../types';

/**
 * `onChanged` is passed only for an admin: it turns on Amend and Reverse for
 * session games and shared expenses, and runs after either succeeds.
 */
export default function LedgerList({ entries, showMember = false, userId, onChanged }: { entries: LedgerActivityView[]; showMember?: boolean; userId?: string; onChanged?: () => void }) {
  return (
    <ul aria-label="Transactions" className="divide-y divide-slate-100 rounded-xl border border-slate-200 bg-white">
      {entries.map((activity) => {
        if (activity.game || activity.expense) return <LedgerGroupRow key={activity.id} activity={activity} userId={userId} mineOnly={!showMember} onChanged={onChanged} />;
        const entry = activity.entry;
        if (!entry) return null;
        const isCredit = entry.amount_cents >= 0;
        const canCorrect = onChanged && entry.kind === 'player_topup' && !entry.reversed;
        const amendURL = `/admin/transactions/${entry.transaction_id}/amend`;
        const { label, Icon, style } = CATEGORIES[entry.category] ?? CATEGORIES.other;
        return (
          <li key={entry.id} className="flex items-start gap-3 p-4">
            <span className={`mt-0.5 flex h-10 w-10 shrink-0 items-center justify-center rounded-xl ${style}`} role="img" aria-label={label}>
              <Icon className="h-5 w-5" aria-hidden="true" />
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex items-start justify-between gap-3">
                <p className="break-words text-sm font-semibold text-slate-900">{entry.description.trim() || label}</p>
                <span className={`shrink-0 text-sm font-semibold tabular-nums ${isCredit ? 'text-primary-700' : 'text-slate-700'}`}>
                  {isCredit ? '+' : ''}{formatCents(entry.amount_cents)}
                </span>
              </div>
              <div className="mt-1 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 text-xs text-slate-500">
                <span>{formatInTimeZone(entry.occurred_at, 'Australia/Sydney', 'd MMM yyyy')} · {label}</span>
                <span className="tabular-nums">Balance {formatCents(entry.balance_after_cents)}</span>
              </div>
              <div className="mt-2 flex flex-wrap items-center gap-2 text-xs">
                {showMember && <span className="font-medium text-slate-700">{entry.member_name}{entry.inactive ? ' · Inactive' : ''}</span>}
                {entry.source === 'splitwise' && <span className="inline-flex items-center gap-1 rounded-md bg-emerald-50 px-2 py-0.5 text-emerald-800" title="Imported from Splitwise">
                  <Split className="h-3 w-3" aria-hidden="true" />Source: Splitwise
                </span>}
                {activity.topup_history?.some((item) => item.action === 'amended') && <span className="rounded-md bg-slate-100 px-2 py-0.5 text-slate-600">Amended</span>}
                {entry.reversed && <span className="rounded-md bg-slate-100 px-2 py-0.5 text-slate-600">Reversed</span>}
                {canCorrect && <>
                  <Link className="underline" to={amendURL} aria-label={`Amend ${entry.description || 'top-up'}`}>Amend</Link>
                  <Link className="underline" to={`${amendURL}?action=reverse`} aria-label={`Reverse ${entry.description || 'top-up'}`}>Reverse</Link>
                </>}
              </div>
              {activity.topup_history && activity.topup_history.length > 0 && (
                <details className="mt-2">
                  <summary className="cursor-pointer text-xs text-slate-600">View correction history</summary>
                  <CorrectionHistory history={activity.topup_history} className="mt-2" />
                </details>
              )}
            </div>
          </li>
        );
      })}
    </ul>
  );
}
