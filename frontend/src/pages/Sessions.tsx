import { useEffect, useMemo, useRef, type KeyboardEvent } from 'react';
import { CalendarDays, Loader2 } from 'lucide-react';
import { Link, useSearchParams } from 'react-router-dom';
import { useAuth } from '../context/useAuth';
import { api } from '../services/api';
import { useLoad } from '../hooks/useLoad';
import { usePagedLoad } from '../hooks/usePagedLoad';
import SessionCard from '../components/sessions/SessionCard';
import PastSessionCard from '../components/sessions/PastSessionCard';
import LoadError from '../components/ui/LoadError';
import type { PastSession } from '../types';

type Tab = 'upcoming' | 'history';

const TABS: Array<{ id: Tab; label: string }> = [
  { id: 'upcoming', label: 'Upcoming' },
  { id: 'history', label: 'History' },
];

const HISTORY_PAGE_SIZE = 50;
const pastSessionId = (session: PastSession) => session.session_id;

/** A date from the URL, or '' when it is absent or is not a real YYYY-MM-DD day. */
function readDate(value: string | null): string {
  if (!value || !/^\d{4}-\d{2}-\d{2}$/.test(value)) return '';
  const day = new Date(`${value}T00:00:00Z`);
  return !Number.isNaN(day.getTime()) && day.toISOString().startsWith(value) ? value : '';
}

export default function Sessions() {
  const { user, isAdmin } = useAuth();

  // The view and the history dates live in the URL, so a link, a reload and
  // the browser's Back keep them. A value that is not valid means the default.
  const [searchParams, setSearchParams] = useSearchParams();
  const tab: Tab = searchParams.get('view') === 'history' ? 'history' : 'upcoming';
  const from = readDate(searchParams.get('from'));
  const to = readDate(searchParams.get('to'));
  const isRangeReversed = from !== '' && to !== '' && from > to;
  const filters = useMemo(() => ({ ...(from ? { from } : {}), ...(to ? { to } : {}) }), [from, to]);
  const hasFilters = from !== '' || to !== '';

  // A change of view is a step that Back returns from. The dates belong to History.
  const selectTab = (next: Tab) => setSearchParams(next === 'history' ? { view: 'history' } : {});
  // A change of date replaces the entry, so Back does not replay each edit.
  const setDates = (next: { from?: string; to?: string }) =>
    setSearchParams({ view: 'history', ...(next.from ? { from: next.from } : {}), ...(next.to ? { to: next.to } : {}) }, { replace: true });

  const tabRefs = useRef<Partial<Record<Tab, HTMLButtonElement | null>>>({});
  const onTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    const index = TABS.findIndex(({ id }) => id === tab);
    const target = {
      ArrowRight: TABS[(index + 1) % TABS.length],
      ArrowLeft: TABS[(index + TABS.length - 1) % TABS.length],
      Home: TABS[0],
      End: TABS[TABS.length - 1],
    }[event.key];
    if (!target) return;
    event.preventDefault();
    tabRefs.current[target.id]?.focus();
    if (target.id !== tab) selectTab(target.id);
  };

  const upcoming = useLoad(async () => {
    const [sessions, club] = await Promise.all([api.listSessions(), api.getClub()]);
    return { sessions, club };
  });
  const sessions = upcoming.data?.sessions;
  const club = upcoming.data?.club;

  // History is fetched when it is first opened rather than up front — most
  // visits to this page are to RSVP for the next game. Each page is read once:
  // an empty or failed reply stays on screen until the member retries. New
  // dates are a new list, so paging starts again from the first page.
  const history = usePagedLoad(
    (offset) => api.listSessionHistory(HISTORY_PAGE_SIZE, offset, filters),
    pastSessionId,
    { enabled: tab === 'history' && !isRangeReversed, key: `${from}|${to}` },
  );
  const past = history.items;

  // Load more goes away when the last page arrives, and Retry goes away when
  // a retry starts. Keep the keyboard position in the list instead of letting
  // focus fall back to the top of the page.
  const shownCount = useRef<HTMLParagraphElement>(null);
  const loadMoreButton = useRef<HTMLButtonElement>(null);
  const moveFocusWhenDone = useRef(false);
  useEffect(() => {
    if (history.isLoadingMore || history.moreError || !moveFocusWhenDone.current) return;
    moveFocusWhenDone.current = false;
    if (!history.hasMore) shownCount.current?.focus();
    else if (!loadMoreButton.current?.contains(document.activeElement)) loadMoreButton.current?.focus();
  }, [history.hasMore, history.isLoadingMore, history.moreError]);
  const loadMore = () => {
    moveFocusWhenDone.current = true;
    void history.loadMore();
  };

  return (
    <div className="space-y-6">
      <div className="page-heading">
        <p className="page-kicker">Club schedule</p>
        <h1 className="page-title">Sessions</h1>
        <p className="page-description">RSVP for upcoming games or review sessions you have already played.</p>
      </div>

      <Link to="/games" className="btn-outline">Head-to-head records</Link>

      <div className="grid grid-cols-2 gap-1 rounded-xl bg-slate-100 p-1" role="tablist" aria-label="Session views">
        {TABS.map(({ id, label }) => (
          <button
            key={id}
            ref={(element) => { tabRefs.current[id] = element; }}
            type="button"
            role="tab"
            id={`sessions-tab-${id}`}
            aria-selected={tab === id}
            aria-controls={`sessions-panel-${id}`}
            tabIndex={tab === id ? 0 : -1}
            onClick={() => { if (tab !== id) selectTab(id); }}
            onKeyDown={onTabKeyDown}
            className={`min-h-11 rounded-lg px-4 py-2 text-sm font-semibold transition-colors ${
              tab === id
                ? 'bg-white text-slate-950 shadow-sm'
                : 'text-slate-500 hover:text-slate-800'
            }`}
          >
            {label}
          </button>
        ))}
      </div>

      {tab === 'upcoming' && (
        <div role="tabpanel" id="sessions-panel-upcoming" aria-labelledby="sessions-tab-upcoming">
          {!sessions ? (
            upcoming.isLoading ? (
              <div className="card flex min-h-40 items-center justify-center">
                <Loader2 className="h-8 w-8 animate-spin text-primary-700" />
              </div>
            ) : (
              <LoadError message="Could not load upcoming sessions." onRetry={upcoming.reload} />
            )
          ) : sessions.length === 0 ? (
            <div className="card p-8 text-center">
              <CalendarDays className="mx-auto mb-4 h-12 w-12 text-slate-300" />
              <p className="font-medium text-slate-700">No upcoming sessions scheduled</p>
              <p className="text-sm text-slate-500 mt-1">Check back later for new sessions</p>
            </div>
          ) : (
            <div className="space-y-3">
              {sessions.map((session) => (
                <SessionCard isAdmin={isAdmin} currentUserId={user?.id} key={session.id} session={session} venueName={club?.venue_name} courtNumber={club?.court_number} timeFormat={club?.time_format} />
              ))}
            </div>
          )}
        </div>
      )}

      {tab === 'history' && (
        <div role="tabpanel" id="sessions-panel-history" aria-labelledby="sessions-tab-history" className="space-y-4">
          <fieldset className="card p-4">
            <legend className="sr-only">Show sessions played between two dates</legend>
            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="label" htmlFor="history-from">From</label>
                <input
                  id="history-from"
                  className="input"
                  type="date"
                  value={from}
                  max={to || undefined}
                  aria-invalid={isRangeReversed || undefined}
                  aria-describedby={isRangeReversed ? 'history-range-error' : undefined}
                  onChange={(event) => setDates({ from: event.target.value, to })}
                />
              </div>
              <div>
                <label className="label" htmlFor="history-to">To</label>
                <input
                  id="history-to"
                  className="input"
                  type="date"
                  value={to}
                  min={from || undefined}
                  aria-invalid={isRangeReversed || undefined}
                  aria-describedby={isRangeReversed ? 'history-range-error' : undefined}
                  onChange={(event) => setDates({ from, to: event.target.value })}
                />
              </div>
            </div>
            {isRangeReversed && (
              <p id="history-range-error" role="alert" className="mt-3 text-sm text-red-700">
                The from date must be on or before the to date.
              </p>
            )}
            {hasFilters && (
              <button type="button" className="btn-ghost mt-3 text-sm" onClick={() => setDates({})}>Clear dates</button>
            )}
          </fieldset>

          {isRangeReversed ? null : !past ? (
            history.error && !history.isLoading ? (
              <LoadError message="Could not load session history." onRetry={history.reload} />
            ) : (
              <div className="card flex min-h-40 items-center justify-center">
                <Loader2 className="h-8 w-8 animate-spin text-primary-700" />
              </div>
            )
          ) : past.length === 0 ? (
            <div className="card p-8 text-center">
              <CalendarDays className="mx-auto mb-4 h-12 w-12 text-slate-300" />
              <p className="font-medium text-slate-700">
                {hasFilters ? 'No sessions between these dates' : 'No sessions have been played yet'}
              </p>
            </div>
          ) : (
            <>
              <div className="space-y-3">
                {past.map((session) => (
                  <PastSessionCard key={session.session_id} session={session} isAdmin={isAdmin} />
                ))}
              </div>
              <p ref={shownCount} tabIndex={-1} role="status" aria-live="polite" className="text-center text-sm text-slate-600">
                Showing {past.length} of {Math.max(history.total, past.length)} sessions
              </p>
              {history.moreError && !history.isLoadingMore ? (
                <LoadError variant="notice" message="Could not load more sessions." onRetry={loadMore} />
              ) : history.hasMore && (
                <button
                  ref={loadMoreButton}
                  type="button"
                  className="btn-outline w-full"
                  onClick={loadMore}
                  aria-disabled={history.isLoadingMore}
                  aria-label={history.isLoadingMore ? 'Loading more sessions' : 'Load more sessions'}
                >
                  {history.isLoadingMore ? 'Loading…' : 'Load more'}
                </button>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}
