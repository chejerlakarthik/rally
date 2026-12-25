import { Link } from 'react-router-dom';
import { formatInTimeZone } from 'date-fns-tz';
import { formatSessionDate } from '../../utils/session-display';
import { formatCents } from '../money/format';
import type { PastSession } from '../../types';

interface PastSessionCardProps {
  session: PastSession;
  /** Admins get a way to act on a session nobody has costed yet. */
  isAdmin?: boolean;
}

/**
 * A finished session.
 *
 * Unsettled ones are shown rather than hidden — an uncosted session is exactly
 * the thing the admin needs reminding about.
 */
export default function PastSessionCard({ session, isAdmin }: PastSessionCardProps) {
  const playedAt = session.starts_at ?? session.ends_at;
  const playedDate = session.imported_date
    ? formatSessionDate(session.imported_date, 'EEE d MMM yyyy')
    : playedAt && formatInTimeZone(playedAt, 'Australia/Sydney', 'EEE d MMM yyyy');

  const cancelled = session.status === 'cancelled';

  return (
    <div className="rounded-xl border border-slate-200 bg-white p-4">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="font-semibold text-slate-900 truncate">{session.title}</h3>
          {playedDate && (
            <p className="text-sm text-slate-500 mt-0.5">
              {session.date_basis === 'recorded' && 'Recorded '}{playedDate}
            </p>
          )}
        </div>

        {cancelled ? (
          <span className="rounded-full border border-slate-300 bg-slate-100 px-2 py-0.5 text-xs font-medium text-slate-700 whitespace-nowrap">Cancelled</span>
        ) : session.settled ? (
          <span className="text-sm font-semibold text-slate-800 tabular-nums whitespace-nowrap">
            {formatCents(session.total_cents)}
          </span>
        ) : (
          <span className="rounded-full border border-secondary-300 bg-secondary-50 px-2 py-0.5 text-xs font-medium text-secondary-700 whitespace-nowrap">
            Not settled
          </span>
        )}
      </div>

      {!cancelled && !session.imported_date && <Link to={`/sessions/${session.session_id}/games`} className="mt-3 inline-block text-sm font-medium text-primary-700">Game scores</Link>}
      <div className="mt-3 flex flex-wrap items-center justify-between gap-2">
        {cancelled ? (
          <span className="text-sm text-slate-500">No settlement required</span>
        ) : session.settled ? (
          <>
            <span className="text-sm text-slate-500">
              {session.player_count} {session.player_count === 1 ? 'player' : 'players'}{session.imported_date && ' · Settled in Splitwise'}
            </span>
            <Link
              to={`/sessions/${session.session_id}/settlement`}
              className="text-sm font-medium text-primary-600 hover:text-primary-700"
            >
              See the split
            </Link>
          </>
        ) : (
          <>
            <span className="text-sm text-slate-500">Nobody has costed this yet</span>
            {isAdmin && (
              <Link
                to={`/admin/sessions/${session.session_id}/settle`}
                className="text-sm font-medium text-primary-600 hover:text-primary-700"
              >
                Settle it
              </Link>
            )}
          </>
        )}
      </div>
    </div>
  );
}
