import { useEffect, useMemo, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { Loader2 } from 'lucide-react';
import { api } from '../services/api';
import { assistantError } from '../components/assistant/errors';
import { SettlementForm } from './AdminSettlement';
import AdminSharedExpense from './AdminSharedExpense';
import AdminTopupCorrection from './AdminTopupCorrection';
import type { AmendSeed } from '../types';

/**
 * Opens the right form in amend mode for a transaction: the advanced
 * settlement form for a session settlement, the expense form for a shared
 * expense. Both start from the recorded inputs the server returns.
 */
export default function AdminTransactionAmend() {
  const { id } = useParams<{ id: string }>();
  return <AmendLoader key={id} transactionId={id ?? ''} />;
}

function AmendLoader({ transactionId }: { transactionId: string }) {
  const [search] = useSearchParams();
  const reverse = search.get('action') === 'reverse';
  const [seed, setSeed] = useState<AmendSeed | null>(null);
  const [error, setError] = useState('');

  useEffect(() => {
    let active = true;
    api.getAmendSeed(transactionId)
      .then((result) => { if (active) setSeed(result); })
      .catch((err) => { if (active) setError(assistantError(err, 'Could not open this transaction for amending. Try again.')); });
    return () => { active = false; };
  }, [transactionId]);

  // The forms reload when this identity changes, so it is made once per seed.
  const settlement = useMemo(() => seed?.settlement ? { transactionId, seed: seed.settlement } : undefined, [seed, transactionId]);
  const expense = useMemo(() => seed?.expense ? { transactionId, seed: seed.expense } : undefined, [seed, transactionId]);

  if (error) return <Notice>{error}</Notice>;
  if (!seed) return <div role="status" className="card flex justify-center p-8"><Loader2 className="h-6 w-6 animate-spin text-primary-600" /><span className="sr-only">Loading transaction</span></div>;
  if (!seed.actionable) return <Notice>This transaction was already reversed or amended. Open the ledger to change its current version.</Notice>;
  if (seed.topup) return <AdminTopupCorrection key={reverse ? 'reverse' : 'amend'} seed={{ ...seed, topup: seed.topup }} reverse={reverse} />;
  if (settlement) return <SettlementForm sessionId={settlement.seed.session_id} amend={settlement} />;
  if (expense) return <AdminSharedExpense amend={expense} />;
  return <Notice>This kind of transaction cannot be amended.</Notice>;
}

function Notice({ children }: { children: React.ReactNode }) {
  return (
    <div className="mx-auto max-w-2xl space-y-4">
      <div role="alert" className="card p-6 text-sm text-slate-700">{children}</div>
      <Link className="text-sm font-medium text-primary-700 underline" to="/money?tab=ledger">Back to the ledger</Link>
    </div>
  );
}
