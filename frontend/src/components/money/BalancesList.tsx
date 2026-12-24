import { useRef, useState } from 'react';
import DeliveryStatus from '../notifications/DeliveryStatus';
import Avatar from '../ui/Avatar';
import BalanceChip from './BalanceChip';
import { balanceState, formatCents } from './format';
import { api } from '../../services/api';
import { balanceNudgeMessage } from '../../services/balance-nudge';
import type { PlayerBalance } from '../../types';

interface BalancesListProps {
  balances: PlayerBalance[];
  lowThresholdCents: number;
  currentUserId?: string;
  canNudge?: boolean;
}

type NudgeStatus = {
  state: 'sending' | 'sent' | 'error';
  message?: string;
  notificationId?: string;
};

function apiMessage(error: unknown) {
  return (error as { response?: { data?: { message?: string } } })?.response?.data?.message
    || 'Could not send the reminder. Please try again.';
}

/**
 * Everyone's balance, visible to everyone.
 *
 * The club already worked this way in Splitwise and is comfortable with it, and
 * it saves the admin from being the only person who can answer "am I square?".
 */
export default function BalancesList({ balances, lowThresholdCents, currentUserId, canNudge = false }: BalancesListProps) {
  const requestIds = useRef<Record<string, string>>({});
  const [nudges, setNudges] = useState<Record<string, NudgeStatus>>({});

  if (balances.length === 0) {
    return <p className="text-sm text-slate-500 py-8 text-center">No members yet.</p>;
  }

  // Whoever is furthest behind is who the admin needs to see first.
  const ordered = [...balances].sort((a, b) => a.balance_cents - b.balance_cents);
  const owing = ordered.filter((b) => b.balance_cents < 0);
  const clubTotal = balances.reduce((sum, b) => sum + b.balance_cents, 0);

  async function nudge(balance: PlayerBalance) {
    setNudges((current) => ({ ...current, [balance.user_id]: { state: 'sending' } }));
    try {
      const requestId = requestIds.current[balance.user_id] ||= crypto.randomUUID();
      const result = await api.nudgeBalance(balance.user_id, requestId);
      setNudges((current) => ({
        ...current,
        [balance.user_id]: {
          state: 'sent',
          notificationId: result.notification_id,
          message: balanceNudgeMessage(result, balance.name),
        },
      }));
    } catch (error) {
      setNudges((current) => ({
        ...current,
        [balance.user_id]: { state: 'error', message: apiMessage(error) },
      }));
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex items-baseline justify-between px-1">
        <span className="text-sm text-slate-600">
          {owing.length === 0
            ? 'Everyone is in credit'
            : `${owing.length} ${owing.length === 1 ? 'member owes' : 'members owe'} the club`}
        </span>
        <span className="text-sm text-slate-500 tabular-nums">
          {formatCents(clubTotal)} held
        </span>
      </div>

      <ul className="divide-y divide-slate-100 rounded-xl border border-slate-200 bg-white">
        {ordered.map((balance) => {
          const nudgeStatus = nudges[balance.user_id];
          const reminderDisabled = nudgeStatus?.state === 'sending' || nudgeStatus?.state === 'sent';
          const showNudge = canNudge
            && balance.user_id !== currentUserId
            && balance.balance_cents < 2000;
          return (
            <li key={balance.user_id} className="grid min-h-[3.75rem] grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-2 px-3 py-2 sm:gap-x-3 sm:px-4">
              <Avatar src={balance.profile_picture} name={balance.name} size="sm" />
              <p className="truncate text-sm font-medium text-slate-800">
                {balance.name}
                {balance.user_id === currentUserId && (
                  <span className="ml-2 text-xs font-normal text-slate-400">you</span>
                )}
              </p>
              <div className="flex items-center gap-2">
                {showNudge && (
                  <button
                    type="button"
                    className="min-h-10 px-1 text-sm font-medium text-primary-700 enabled:hover:underline focus-visible:outline-primary-700 disabled:text-slate-500"
                    disabled={reminderDisabled}
                    aria-label={reminderDisabled ? undefined : `Remind ${balance.name} to top up`}
                    onClick={() => void nudge(balance)}
                  >
                    {nudgeStatus?.state === 'sending'
                      ? 'Sending…'
                      : nudgeStatus?.state === 'sent'
                        ? 'Recorded'
                        : 'Remind'}
                  </button>
                )}
                <BalanceChip
                  cents={balance.balance_cents}
                  state={balanceState(balance.balance_cents, lowThresholdCents)}
                  compact
                />
              </div>
              {nudgeStatus?.message && (
                <div className="col-span-full sm:col-start-2 sm:col-end-4">
                  <p
                    role={nudgeStatus.state === 'error' ? 'alert' : 'status'}
                    className={`mt-1 text-xs ${nudgeStatus.state === 'error' ? 'text-red-600' : 'text-slate-500'}`}
                  >
                    {nudgeStatus.message}
                  </p>
                  {canNudge && nudgeStatus.notificationId && <DeliveryStatus notificationId={nudgeStatus.notificationId} />}
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
