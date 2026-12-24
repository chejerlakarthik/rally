import { useState } from 'react';
import { Link } from 'react-router-dom';
import { ChevronDown, PencilLine, Split } from 'lucide-react';
import { format, parseISO } from 'date-fns';
import { formatInTimeZone } from 'date-fns-tz';
import type { CorrectionHistoryItem, LedgerActivityView } from '../../types';
import { api } from '../../services/api';
import { formatCents } from './format';
import { CATEGORIES, SHARED_EXPENSE } from './categories';
import CorrectionHistory from './CorrectionHistory';
import ReverseTransaction from './ReverseTransaction';

interface GroupShare {
  id: string;
  user_id?: string | null;
  member_name: string;
  inactive: boolean;
  share_cents: number;
  paid_cents: number;
  amount_cents: number;
  balance_after_cents: number;
  guest_names?: string[];
}

/** A session game or a shared expense, read the same way by one row. */
interface Group {
  noun: 'settlement' | 'expense';
  title: string;
  icon: (typeof CATEGORIES)['other'];
  dateLine: string;
  totalCents: number;
  totalLabel: string;
  shares: GroupShare[];
  memberCount: number;
  payerLabel?: string;
  source?: 'splitwise';
  reversed: boolean;
  amended: boolean;
  reason?: string;
  history?: CorrectionHistoryItem[];
  sharesAvailable: boolean;
  transactionId?: string;
  /** Imported history has no handler, so it offers no Amend or Reverse. */
  correctable: boolean;
  note: string;
  consequence: string;
}

function toGroup(activity: LedgerActivityView): Group | null {
  const { game, expense } = activity;
  if (game) {
    const recordedDate = formatInTimeZone(activity.occurred_at, 'Australia/Sydney', 'yyyy-MM-dd');
    const recorded = game.date_basis !== 'recorded' && recordedDate !== game.played_date
      ? ` · Recorded ${formatInTimeZone(activity.occurred_at, 'Australia/Sydney', 'd MMM yyyy')}` : '';
    return {
      noun: 'settlement',
      title: game.title,
      icon: CATEGORIES.session,
      dateLine: `${game.date_basis === 'recorded' ? 'Recorded' : 'Played'} ${format(parseISO(game.played_date), 'd MMM yyyy')}${recorded}`,
      totalCents: game.total_charged_cents,
      totalLabel: 'Total charged',
      shares: game.shares.map((share) => ({ ...share, share_cents: share.charge_cents })),
      // A member an amend removed is listed at $0 but did not play.
      memberCount: game.shares.filter((share) => !share.former).length,
      source: game.source,
      reversed: game.reversed,
      amended: !!game.amended,
      reason: game.reason,
      history: game.history,
      sharesAvailable: true,
      transactionId: game.transaction_id,
      correctable: !!game.transaction_id && game.source !== 'splitwise',
      note: game.amended ? 'Balances are recalculated from the amended figures.'
        : `Balances are after this game was recorded.${game.source_count > 1 ? ' Includes the regular and extra-hour charges.' : ''}`,
      consequence: 'This undoes the settlement for every player and returns the session to awaiting settlement. Each player is notified.',
    };
  }
  if (expense) {
    const icon = expense.category && expense.category !== 'other' ? CATEGORIES[expense.category] ?? SHARED_EXPENSE : SHARED_EXPENSE;
    return {
      noun: 'expense',
      title: expense.description.trim() || 'Shared expense',
      icon,
      dateLine: `${format(parseISO(expense.occurred_on), 'd MMM yyyy')} · Shared expense`,
      totalCents: expense.total_cents,
      totalLabel: 'Total',
      shares: expense.shares,
      memberCount: expense.shares_available ? expense.shares.filter((share) => share.share_cents > 0).length : expense.shares.length,
      payerLabel: expense.payer.bank ? 'Paid by club bank' : `Paid by ${expense.payer.name}`,
      reversed: expense.reversed,
      amended: expense.amended,
      reason: expense.reason,
      history: expense.history,
      sharesAvailable: expense.shares_available,
      transactionId: expense.transaction_id,
      correctable: true,
      note: expense.amended ? 'Balances are recalculated from the amended figures.' : 'Balances are after this expense was recorded.',
      consequence: 'This undoes the whole expense for every member who shared it, and for the payer. Each of them is notified.',
    };
  }
  return null;
}

/**
 * One ledger row per chain: a session game or a shared expense, with each
 * member's share inside it. An amended chain shows its current amounts; a
 * reversed one shows its amounts in grey. `onChanged` is passed only for an
 * admin, and turns on Amend and Reverse.
 */
export default function LedgerGroupRow({ activity, userId, mineOnly, onChanged }: {
  activity: LedgerActivityView; userId?: string; mineOnly: boolean; onChanged?: () => void;
}) {
  const [expanded, setExpanded] = useState(false);
  const group = toGroup(activity);
  if (!group) return null;
  const ownShare = group.shares.find((share) => share.user_id === userId);
  const detailsId = `group-shares-${activity.id}`;
  const muted = group.reversed ? 'text-slate-400' : '';
  const { Icon } = group.icon;
  const canCorrect = !!onChanged && group.correctable && !group.reversed && !!group.transactionId;

  return (
    <li>
      <button type="button" className="flex w-full items-start gap-3 rounded-xl p-4 text-left transition-colors hover:bg-slate-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary-500"
        aria-expanded={expanded} aria-controls={detailsId} aria-label={`${expanded ? 'Hide' : 'Show'} shares for ${group.title}`}
        onClick={() => setExpanded((value) => !value)}>
        <span className={`mt-0.5 flex h-10 w-10 shrink-0 items-center justify-center rounded-xl ${group.icon.style}`} role="img" aria-label={group.icon.label}>
          <Icon className="h-5 w-5" aria-hidden="true" />
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex items-start justify-between gap-3">
            <span className={`break-words text-sm font-semibold ${muted || 'text-slate-900'}`}>{group.title}</span>
            <span className="shrink-0 text-right">
              <span className={`block text-sm font-semibold tabular-nums ${group.reversed ? 'text-slate-400 line-through' : 'text-slate-900'}`}>{formatCents(group.totalCents)}</span>
              <span className="block text-xs text-slate-500">{group.totalLabel}</span>
            </span>
          </span>
          <span className="mt-1 block text-xs text-slate-500">{group.dateLine}</span>
          <span className="mt-2 flex flex-wrap items-center gap-2 text-xs">
            <span className="font-medium text-slate-600">{group.memberCount} {group.memberCount === 1 ? 'member' : 'members'}</span>
            {group.payerLabel && <span className="font-medium text-slate-600">{group.payerLabel}</span>}
            {mineOnly && ownShare && (group.sharesAvailable
              ? <span className={`font-medium ${muted || 'text-primary-700'}`}>Your share {formatCents(ownShare.share_cents)}</span>
              : <span className={`font-medium ${muted || 'text-primary-700'}`}>Your balance change {formatCents(ownShare.amount_cents)}</span>)}
            {group.source === 'splitwise' && <span className="inline-flex items-center gap-1 rounded-md bg-emerald-50 px-2 py-0.5 text-emerald-800">
              <Split className="h-3 w-3" aria-hidden="true" />Source: Splitwise
            </span>}
            {group.reversed
              ? <span className="rounded-md bg-slate-100 px-2 py-0.5 text-slate-600">Reversed</span>
              : group.amended && <span className="rounded-md bg-amber-50 px-2 py-0.5 font-medium text-amber-800">Amended</span>}
          </span>
          {group.reason && (group.amended || group.reversed) && <span className="mt-1 block break-words text-xs text-slate-500">Reason: {group.reason}</span>}
          <span className="mt-2 inline-flex items-center gap-1 text-xs font-medium text-primary-700">
            {expanded ? 'Hide shares' : 'View shares'}<ChevronDown className={`h-4 w-4 transition-transform ${expanded ? 'rotate-180' : ''}`} aria-hidden="true" />
          </span>
        </span>
      </button>
      {expanded && (
        <div id={detailsId} role="region" aria-label={`${group.title} shares`} className="border-t border-slate-100 bg-slate-50/60 px-4 py-3 sm:pl-[4.5rem]">
          {!group.sharesAvailable && <p className="mb-2 text-xs font-medium text-amber-800">Shares unavailable; showing balance changes.</p>}
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead><tr className="border-b border-slate-200 text-xs text-slate-500">
                <th scope="col" className="py-2 pr-3 text-left font-medium">Member</th>
                <th scope="col" className="whitespace-nowrap px-3 py-2 text-right font-medium">{group.sharesAvailable ? 'Share' : 'Balance change'}</th>
                <th scope="col" className="whitespace-nowrap py-2 pl-3 text-right font-medium">Balance after</th>
              </tr></thead>
              <tbody className="divide-y divide-slate-100">
                {group.shares.map((share) => (
                  <tr key={share.id}>
                    <th scope="row" className="py-3 pr-3 text-left font-medium text-slate-700">
                      {share.member_name}{share.user_id === userId && <span className="ml-1 text-xs font-normal text-slate-500">(you)</span>}
                      {share.inactive && <span className="ml-2 text-xs font-normal text-slate-500">Inactive</span>}
                      {!!share.guest_names?.length && <span className="mt-1 block text-xs font-normal text-slate-500">Includes guest: {share.guest_names.join(', ')}</span>}
                      {group.sharesAvailable && share.paid_cents > 0 && <span className="mt-1 block text-xs font-normal text-slate-500">
                        Paid {formatCents(share.paid_cents)} for the group.
                        {' '}Balance change: {share.amount_cents >= 0 ? '+' : ''}{formatCents(share.amount_cents)}.
                      </span>}
                    </th>
                    <td className={`whitespace-nowrap px-3 py-3 text-right tabular-nums ${muted || 'text-slate-800'}`}>
                      {group.sharesAvailable ? formatCents(share.share_cents) : `${share.amount_cents >= 0 ? '+' : ''}${formatCents(share.amount_cents)}`}
                    </td>
                    <td className="whitespace-nowrap py-3 pl-3 text-right tabular-nums text-slate-500">{formatCents(share.balance_after_cents)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className="mt-2 text-xs text-slate-500">
            {group.reversed ? 'Reversed: these amounts no longer count toward balances.' : group.note}
          </p>
          <CorrectionHistory history={group.history} className="mt-3" />
          {canCorrect && group.transactionId && (
            <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1">
              <Link to={`/admin/transactions/${group.transactionId}/amend`} aria-label={`Amend ${group.title}`}
                className="inline-flex min-h-11 items-center gap-1.5 text-xs font-medium text-slate-600 underline sm:min-h-0">
                <PencilLine className="h-3.5 w-3.5" aria-hidden="true" />Amend
              </Link>
              <ReverseTransaction name={group.title} noun={group.noun} consequence={group.consequence}
                reverse={(body) => api.reverseTransaction(group.transactionId as string, body)} onReversed={() => onChanged?.()} />
            </div>
          )}
        </div>
      )}
    </li>
  );
}
