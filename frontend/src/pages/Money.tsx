import { useCallback, useEffect, useState } from 'react';
import { Loader2, PiggyBank, ReceiptText } from 'lucide-react';
import { Link, useSearchParams } from 'react-router-dom';
import { useAuth } from '../context/useAuth';
import { api } from '../services/api';
import BalancesList from '../components/money/BalancesList';
import LedgerBrowser from '../components/money/LedgerBrowser';
import TopupForm from '../components/money/TopupForm';
import FormDisclosure from '../components/money/FormDisclosure';
import PositionPanel from '../components/money/PositionPanel';
import AssetPurchaseForms from '../components/money/AssetPurchaseForms';
import AssetPurchaseHistory from '../components/money/AssetPurchaseHistory';
import SpendAnalytics from '../components/money/SpendAnalytics';
import type { ClubPosition, PlayerBalance } from '../types';

type Tab = 'balances' | 'ledger' | 'club' | 'analytics';

const TABS: Array<{ id: Tab; label: string }> = [
  { id: 'balances', label: 'Balances' },
  { id: 'ledger', label: 'Ledger' },
  { id: 'club', label: 'Club assets' },
  { id: 'analytics', label: 'Analytics' },
];

export default function Money() {
  const { user, isAdmin } = useAuth();
  const [searchParams, setSearchParams] = useSearchParams();
  const activeTab = TABS.find(({ id }) => id === searchParams.get('tab'))?.id ?? 'balances';
  const setTab = (tab: Tab) => setSearchParams((current) => {
    const next = new URLSearchParams(current);
    next.set('tab', tab);
    return next;
  });

  const [balances, setBalances] = useState<PlayerBalance[]>([]);
  const [revision, setRevision] = useState(0);
  const [positionError, setPositionError] = useState(false);
  const lowThreshold = 2000;
  const [position, setPosition] = useState<ClubPosition | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setError(null);
    setPositionError(false);
    const [balanceList, clubPosition] = await Promise.allSettled([
      api.listBalances(), api.getClubPosition(),
    ]);
    if (balanceList.status === 'fulfilled') setBalances(balanceList.value);
    if (balanceList.status === 'rejected') {
      setError('Could not load balances. Please try again.');
    }
    if (clubPosition.status === 'fulfilled' && clubPosition.value) {
      setPosition(clubPosition.value);
    } else {
      setPositionError(true);
    }
    setRevision((current) => current + 1);
    setIsLoading(false);
  }, []);

  useEffect(() => { void load(); }, [load]);

  if (isLoading) {
    return (
      <div className="card p-8 flex items-center justify-center">
        <Loader2 className="w-8 h-8 text-primary-600 animate-spin" />
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div className="flex items-start justify-between gap-4">
        <div className="page-heading mb-0">
          <p className="page-kicker">Club finances</p>
          <h1 className="page-title">Money</h1>
          <p className="page-description">Check member balances and understand every change to yours.</p>
        </div>

      </div>

      {error && (
        <div className="rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-700">
          {error}
        </div>
      )}

      <div className="grid grid-cols-4 gap-1 rounded-xl bg-slate-100 p-1" role="tablist" aria-label="Money views">
        {TABS.map(({ id, label }) => (
          <button
            key={id}
            role="tab"
            aria-selected={activeTab === id}
            onClick={() => setTab(id)}
            className={`min-h-11 rounded-lg px-1 py-2 text-xs font-semibold transition-colors sm:px-2 sm:text-sm ${
              activeTab === id
                ? 'bg-white text-slate-950 shadow-sm'
                : 'text-slate-500 hover:text-slate-800'
            }`}
          >
            {label}
          </button>
        ))}
      </div>

      {activeTab === 'balances' && (
        <div className="space-y-6">
          {isAdmin && (
            <FormDisclosure
              label="Record top-up"
              icon={<PiggyBank aria-hidden="true" className="h-5 w-5 text-emerald-700" />}
              adjacentAction={
                <Link className="btn-outline gap-2" to="/admin/expenses/new">
                  <ReceiptText aria-hidden="true" className="h-5 w-5 text-amber-700" />
                  Record expense
                </Link>
              }
              successMessage="Top-up recorded."
              onRecorded={() => {
                window.dispatchEvent(new Event('rally:balances-changed'));
                void load();
              }}
            >
              {(actions) => <TopupForm members={balances} {...actions} />}
            </FormDisclosure>
          )}
          <BalancesList
            balances={balances}
            lowThresholdCents={lowThreshold}
            currentUserId={user?.id}
            canNudge={isAdmin}
          />
        </div>
      )}

      {activeTab === 'ledger' && <LedgerBrowser userId={user?.id} revision={revision} canReverse={isAdmin} onChanged={() => {
        window.dispatchEvent(new Event('rally:balances-changed'));
        void load();
      }} />}

      {activeTab === 'analytics' && <SpendAnalytics />}

      {activeTab === 'club' && (
        <div className="space-y-6">
          {positionError && <div role="alert" className="rounded-lg border border-red-200 bg-red-50 p-4 text-sm text-red-700">
            Could not load club assets.
            <button className="ml-2 font-semibold underline" onClick={() => void load()}>Try again</button>
          </div>}
          {position && (isAdmin && !positionError && !position.assets_pending
            ? <AssetPurchaseForms position={position} revision={revision} onRecorded={load} />
            : <PositionPanel position={position} />)}
          {isAdmin && position && !positionError && !position.assets_pending && <AssetPurchaseHistory revision={revision} onRecorded={load} />}
        </div>
      )}
    </div>
  );
}
