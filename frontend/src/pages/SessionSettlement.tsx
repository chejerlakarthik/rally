import { useEffect, useState } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { formatInTimeZone } from 'date-fns-tz';
import { ArrowLeft, Loader2, PencilLine } from 'lucide-react';
import { api } from '../services/api';
import { useAuth } from '../context/useAuth';
import SettlementBreakdown from '../components/settlement/SettlementBreakdown';
import ImportedBreakdown from '../components/settlement/ImportedBreakdown';
import CorrectionHistory from '../components/money/CorrectionHistory';
import ReverseTransaction from '../components/money/ReverseTransaction';
import type { SettlementView } from '../types';

/**
 * What a past session cost, readable by any member.
 *
 * Deliberately not admin-only: the people in a split are the people best placed
 * to notice if it is wrong, and the club already worked this way in Splitwise.
 */
export default function SessionSettlement() {
  const { id } = useParams<{ id: string }>();
  const { isAdmin } = useAuth();
  const navigate = useNavigate();
  const [search] = useSearchParams();
  const settlementId = search.get('settlement_id') || undefined;
  const [view, setView] = useState<SettlementView | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    if (!id) return;
    let active = true;
    setIsLoading(true); setError(null); setView(null);
    api.getSessionSettlement(id, settlementId)
      .then(result => { if (active) setView(result); })
      .catch((e: { response?: { status?: number } }) => { if (active) setError(e.response?.status === 404 ? 'This split is unavailable. The session may not have been settled, or may no longer exist.' : 'Could not load this split. Please try again.'); })
      .finally(() => { if (active) setIsLoading(false); });
    return () => { active = false; };
  }, [id, settlementId, revision]);

  if (isLoading) {
    return (
      <div className="card p-8 flex items-center justify-center">
        <Loader2 className="w-8 h-8 text-primary-600 animate-spin" />
      </div>
    );
  }

  if (error || !view) {
    return (
      <div className="space-y-4">
        <BackLink />
        <div className="card p-8 text-center text-slate-600">{error}</div>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <BackLink />

      <div>
        <h1 className="text-lg font-semibold text-slate-900">{view.session.title}</h1>
        {(view.session.starts_at || view.session.ends_at) && (
          <p className="text-sm text-slate-500 mt-0.5">
            {formatInTimeZone(view.session.starts_at || view.session.ends_at, 'Australia/Sydney', 'EEEE d MMMM yyyy')}
          </p>
        )}
      </div>

      {view.reversed_at && (
        <div className="rounded-lg border border-secondary-300 bg-secondary-50 p-3 text-sm text-secondary-900">
          This settlement was reversed on {formatInTimeZone(view.reversed_at, 'Australia/Sydney', 'd MMM yyyy')}.
        </div>
      )}

      {!view.reversed_at && view.amended && (
        <div role="status" className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900">
          <p className="font-semibold">Amended</p>
          <p className="mt-0.5">These are the amended figures. Balances are recalculated from them.{view.reason && <> Reason: {view.reason}</>}</p>
        </div>
      )}

      {isAdmin && !view.reversed_at && !view.imported && view.settlement_id && (
        <div className="flex flex-wrap items-center gap-x-5 gap-y-1">
          {view.transaction_id && (
            <Link to={`/admin/transactions/${view.transaction_id}/amend`} aria-label={`Amend ${view.session.title}`}
              className="inline-flex min-h-11 items-center gap-1.5 text-sm font-medium text-primary-700 underline sm:min-h-0">
              <PencilLine className="h-4 w-4" aria-hidden="true" />Amend
            </Link>
          )}
          <ReverseTransaction name={view.session.title} noun="settlement"
            buttonClassName="inline-flex min-h-11 items-center gap-1.5 text-sm font-medium text-slate-600 underline sm:min-h-0"
            consequence="This undoes the settlement for every player and returns the session to awaiting settlement. Each player is notified."
            // The generic route is idempotent on request_id and SHARE-locks the members;
            // the settlement route is kept only for a view without a transaction ID.
            reverse={(body) => view.transaction_id
              ? api.reverseTransaction(view.transaction_id, body)
              : api.reverseSettlement(view.settlement_id as string, body)}
            onReversed={() => {
              window.dispatchEvent(new Event('rally:balances-changed'));
              // Show the reversed settlement by its ID: the session itself is now unsettled.
              navigate(`/sessions/${view.session.id}/settlement?settlement_id=${view.settlement_id}`, { replace: true });
              setRevision((value) => value + 1);
            }} />
        </div>
      )}

      {view.imported ? <ImportedBreakdown session={view.imported} /> : <SettlementBreakdown preview={view} rates={view.rates} showRates />}

      <CorrectionHistory history={view.history} />
    </div>
  );
}

function BackLink() {
  return (
    <Link
      to="/sessions"
      className="inline-flex items-center gap-1 text-sm font-medium text-primary-600 hover:text-primary-700"
    >
      <ArrowLeft className="w-4 h-4" />
      Sessions
    </Link>
  );
}
