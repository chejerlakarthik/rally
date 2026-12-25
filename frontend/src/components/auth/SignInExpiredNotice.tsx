import { useSyncExternalStore } from 'react';
import { X } from 'lucide-react';
import { useAuth } from '../../context/useAuth';
import {
  SIGN_IN_EXPIRED_MESSAGE, dismissSignInRequired, isSignInRequired, subscribeSignInRequired,
} from '../../services/auth-session';

// One app-wide message for a session that silent renewal cannot recover. It
// does not sign the member out or leave the page, so a half-filled form stays
// on screen until the member chooses to sign in again.
export default function SignInExpiredNotice() {
  const { login } = useAuth();
  const required = useSyncExternalStore(subscribeSignInRequired, isSignInRequired, () => false);
  if (!required) return null;

  return (
    <div role="alert" className="sticky top-0 z-50 border-b border-amber-200 bg-amber-50 px-4 py-2.5 sm:px-6 lg:px-10">
      <div className="mx-auto flex w-full max-w-6xl items-center justify-between gap-3">
        <p className="min-w-0 text-sm font-medium text-amber-900">{SIGN_IN_EXPIRED_MESSAGE}</p>
        <div className="flex shrink-0 items-center gap-1">
          <button type="button" onClick={login} className="min-h-10 rounded-lg bg-amber-900 px-3 text-sm font-semibold text-white hover:bg-amber-800">
            Sign in again
          </button>
          <button type="button" onClick={dismissSignInRequired} aria-label="Dismiss" className="flex min-h-10 min-w-10 items-center justify-center rounded-lg text-amber-900 hover:bg-amber-100">
            <X className="h-4 w-4" aria-hidden="true" />
          </button>
        </div>
      </div>
    </div>
  );
}
