import { useRef, useState } from 'react';
import { Navigate } from 'react-router-dom';
import { Ban, Clock, LogOut, RefreshCw, UserX, type LucideIcon } from 'lucide-react';
import ThemeSwitch from '../components/ui/ThemeSwitch';
import Avatar from '../components/ui/Avatar';
import { useAuth } from '../context/useAuth';
import { api } from '../services/api';
import { displayName } from '../utils/members';
import { requestAccountSwitch } from '../utils/accountSwitch';
import type { MembershipStatus } from '../types';

type WaitingStatus = Exclude<MembershipStatus, 'approved'>;

// All three statuses land here, because none of them can see the club. They
// are different things to be told, and each has a different next step. The copy
// promises nothing the system does not do: Rally sends no message on approval,
// and the club holds no contact detail, so both point at a person or a button.
const states: Record<WaitingStatus, {
  icon: LucideIcon; iconClass: string; badgeClass: string; title: string; body: string;
}> = {
  pending: {
    icon: Clock, iconClass: 'text-amber-600', badgeClass: 'bg-amber-100',
    title: 'Membership Pending',
    body: 'Your request to join the club is waiting for a club admin to approve it. Rally does not send a message when that happens. Come back to this page and select Check status.',
  },
  rejected: {
    icon: Ban, iconClass: 'text-red-600', badgeClass: 'bg-red-100',
    title: 'Request Not Approved',
    body: 'A club admin did not approve your request to join the club. If you think that is a mistake, contact a club admin. They can tell you what to do next.',
  },
  removed: {
    icon: UserX, iconClass: 'text-slate-600', badgeClass: 'bg-slate-200',
    title: 'No Longer a Member',
    body: 'Your membership of the club has ended. If you think that is a mistake, contact a club admin. They can put you back, and your history is still there.',
  },
};

const results: Record<MembershipStatus, string> = {
  pending: 'Your request is still waiting for approval. Check again later.',
  rejected: 'Your request to join was not approved.',
  removed: 'Your membership has ended.',
  approved: 'Your membership is approved.',
};

type CheckResult = { status: MembershipStatus } | { error: string };

export default function PendingApproval() {
  const { user, isApproved, logout, refreshUser } = useAuth();
  const [checking, setChecking] = useState(false);
  const [result, setResult] = useState<CheckResult | null>(null);
  // State updates are asynchronous, so a ref is what stops a double press.
  const inFlight = useRef(false);

  const shown: WaitingStatus = user && user.membership_status !== 'approved'
    ? user.membership_status
    : 'pending';
  const state = states[shown];
  const Icon = state.icon;

  const checkStatus = async () => {
    if (inFlight.current) return;
    inFlight.current = true;
    setChecking(true);
    setResult(null);
    try {
      let current;
      try {
        current = await api.getMe();
      } catch (error) {
        // A screen left open can outlive its access token. refreshUser renews
        // it, so one retry separates "signed-in session aged" from a real failure.
        if ((error as { response?: { status?: number } })?.response?.status !== 401) throw error;
        await refreshUser();
        current = await api.getMe();
      }
      // The router reads the member from the auth context, so a change has to
      // reach it. An approved member then leaves through the redirect below.
      if (current.membership_status !== user?.membership_status) await refreshUser();
      setResult({ status: current.membership_status });
    } catch {
      setResult({ error: 'We could not check your status. Check your connection and try again.' });
    } finally {
      inFlight.current = false;
      setChecking(false);
    }
  };

  const switchAccount = () => {
    requestAccountSwitch();
    logout();
  };

  if (isApproved) return <Navigate to="/dashboard" replace />;

  return (
    <div className="min-h-screen bg-slate-50 flex items-center justify-center p-4">
      <main className="bg-white rounded-xl shadow-sm border border-slate-200 p-8 max-w-md w-full text-center">
        <div className="flex justify-end"><ThemeSwitch /></div>
        <div className={`w-16 h-16 rounded-full flex items-center justify-center mx-auto mb-6 ${state.badgeClass}`}>
          <Icon className={`w-8 h-8 ${state.iconClass}`} aria-hidden="true" />
        </div>

        <h1 className="text-2xl font-bold text-slate-900 mb-2">{state.title}</h1>
        <p className="text-slate-600 mb-6">{state.body}</p>

        {/* aria-disabled, not disabled: a disabled button drops keyboard focus,
            and the result below is announced while focus stays on this button. */}
        <button
          type="button"
          onClick={checkStatus}
          aria-disabled={checking}
          className={`btn-primary w-full inline-flex items-center justify-center gap-2 ${checking ? 'cursor-not-allowed opacity-60' : ''}`}
        >
          <RefreshCw className={`w-4 h-4 ${checking ? 'animate-spin' : ''}`} aria-hidden="true" />
          {checking ? 'Checking…' : 'Check status'}
        </button>

        {/* Always mounted, so screen readers announce text that arrives later. */}
        <div role="status" className="mt-3 min-h-5 text-sm text-slate-700">
          {result && 'status' in result && (
            <p>
              {results[result.status]}
              {result.status === 'approved' && (
                <> <a href="/dashboard" className="font-medium text-primary-700 underline">Open the club</a></>
              )}
            </p>
          )}
        </div>
        {result && 'error' in result && (
          <p role="alert" className="mt-1 rounded-lg bg-red-50 p-3 text-sm text-red-700">{result.error}</p>
        )}

        {user && (
          <div className="mt-6 rounded-lg bg-slate-50 p-4 text-left">
            <div className="flex items-center gap-3">
              <Avatar src={user.profile_picture} name={displayName(user)} />
              <div className="min-w-0">
                <p className="font-medium text-slate-900">{displayName(user)}</p>
                <p className="break-words text-sm text-slate-500">Signed in as {user.email}</p>
              </div>
            </div>
            <p className="mt-3 text-sm text-slate-600">
              Not the right account? A club invitation works only with the email address it was sent to.
            </p>
          </div>
        )}

        <button type="button" onClick={switchAccount} className="btn-outline mt-4 w-full">
          Sign in with a different account
        </button>
        <button
          type="button"
          onClick={logout}
          className="mt-2 w-full flex items-center justify-center gap-2 px-4 py-2 rounded-lg text-slate-600 hover:bg-slate-100 transition-colors"
        >
          <LogOut className="w-4 h-4" aria-hidden="true" />
          Sign Out
        </button>
      </main>
    </div>
  );
}
