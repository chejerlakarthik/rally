import { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { ArrowLeft, Plus, Calendar, Trash2, Loader2, XCircle, X, Pencil } from 'lucide-react';
import { format, parseISO } from 'date-fns';
import { formatInTimeZone, fromZonedTime } from 'date-fns-tz';
import { api } from '../services/api';
import type { Session, CreateSessionInput, TimeFormat } from '../types';
import { formatSessionTimeRange } from '../utils/session-display';
import Badge from '../components/ui/Badge';
import { parseSydneyDateTime } from '../utils/sydney-time';

export default function AdminSessions() {
  const navigate = useNavigate();
  const [sessions, setSessions] = useState<Session[]>([]);
  const [defaultDeadlineHours, setDefaultDeadlineHours] = useState(50);
  const [editingDeadlineId, setEditingDeadlineId] = useState<string | null>(null);
  const [editedDeadline, setEditedDeadline] = useState('');
  const [isSavingDeadline, setIsSavingDeadline] = useState(false);
  const [editDeadlineError, setEditDeadlineError] = useState('');
  const [timeFormat, setTimeFormat] = useState<TimeFormat>('24h');
  const [isLoading, setIsLoading] = useState(true);
  const [showForm, setShowForm] = useState(false);
  const [createError, setCreateError] = useState('');
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [deletingId, setDeletingId] = useState<string | null>(null);

  // Cancel modal state
  const [cancellingSession, setCancellingSession] = useState<Session | null>(null);
  const [cancelReason, setCancelReason] = useState('');
  const [isCancelling, setIsCancelling] = useState(false);
  const [cancelError, setCancelError] = useState('');
  const [sessionError, setSessionError] = useState('');
  const cancelReasonInput = useRef<HTMLTextAreaElement>(null);
  const cancelTrigger = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (cancellingSession) cancelReasonInput.current?.focus();
    else cancelTrigger.current?.focus();
  }, [cancellingSession]);

  const closeCancellation = () => {
    if (isCancelling) return;
    setCancellingSession(null);
    setCancelReason('');
    setCancelError('');
  };

  const [formData, setFormData] = useState<CreateSessionInput>({
    title: '',
    description: '',
    session_date: '',
    start_time: '20:00',
    end_time: '22:00',
    courts: 2,
    is_recurring: false,
    occurrences: 4,
  });

  // Deadline customisation state
  const [useCustomDeadline, setUseCustomDeadline] = useState(false);
  const [deadlineDatetime, setDeadlineDatetime] = useState(''); // for one-off (datetime-local value)
  const [deadlineDaysBefore, setDeadlineDaysBefore] = useState(3); // for recurring
  const [deadlineTime, setDeadlineTime] = useState('23:59'); // for recurring
  const [deadlineError, setDeadlineError] = useState('');

  // Auto-generate title based on date
  const generateTitle = (dateStr: string) => {
    if (!dateStr) return '';
    const date = new Date(dateStr);
    return format(date, 'EEEE - dd MMM yyyy');
  };

  useEffect(() => {
    loadSessions();
  }, []);

  const loadSessions = async () => {
    try {
      const [data, cancelled, club] = await Promise.all([api.listSessions(), api.listCancelledSessions(), api.getClub().catch(() => null)]);
      setSessions([...data, ...cancelled].sort((a, b) =>
        a.session_date.localeCompare(b.session_date) || a.start_time.localeCompare(b.start_time)));
      setTimeFormat(club?.time_format || '24h');
      setDefaultDeadlineHours(club?.rsvp_deadline_hours ?? 50);
    } catch (error) {
      console.error('Failed to load sessions:', error);
    } finally {
      setIsLoading(false);
    }
  };

  const computeRsvpDeadline = (): Date | null | undefined => {
    if (!useCustomDeadline) return undefined;

    if (formData.is_recurring) {
      // Compute deadline relative to the first session date
      if (!formData.session_date || !deadlineTime) return null;
      const date = new Date(`${formData.session_date}T00:00:00Z`);
      if (Number.isNaN(date.getTime())) return null;
      date.setUTCDate(date.getUTCDate() - deadlineDaysBefore);
      return parseSydneyDateTime(`${date.toISOString().slice(0, 10)}T${deadlineTime}:59`);
    } else {
      // One-off: use the datetime-local value directly
      return parseSydneyDateTime(deadlineDatetime);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setDeadlineError('');
    setCreateError('');

    // Reject Sydney clock times that disappear during the daylight saving jump.
    const deadline = computeRsvpDeadline();
    if (useCustomDeadline) {
      if (!deadline) {
        setDeadlineError('Choose a valid Sydney date and time. This clock time does not exist.');
        return;
      }
      if (deadline < new Date()) {
        setDeadlineError('RSVP deadline cannot be in the past');
        return;
      }
      const startsAt = fromZonedTime(`${formData.session_date}T${formData.start_time}`, 'Australia/Sydney');
      if (deadline > startsAt) {
        setDeadlineError('RSVP deadline cannot be after the session starts');
        return;
      }
    }

    setIsSubmitting(true);
    try {
      const input: CreateSessionInput = {
        ...formData,
        title: generateTitle(formData.session_date),
        recurring_day_of_week: formData.is_recurring
          ? new Date(formData.session_date).getDay()
          : undefined,
        occurrences: formData.is_recurring ? formData.occurrences : undefined,
        rsvp_deadline: deadline
          ? formatInTimeZone(deadline, 'Australia/Sydney', "yyyy-MM-dd'T'HH:mm:ssXXX")
          : undefined,
      };
      await api.createSession(input);
      setShowForm(false);
      setFormData({
        title: '',
        description: '',
        session_date: '',
        start_time: '20:00',
        end_time: '22:00',
        courts: 2,
        is_recurring: false,
        occurrences: 4,
      });
      setUseCustomDeadline(false);
      setDeadlineDatetime('');
      setDeadlineDaysBefore(3);
      setDeadlineTime('23:59');
      await loadSessions();
    } catch (error) {
      const response = error as { response?: { data?: { error?: string } } };
      setCreateError(response.response?.data?.error || 'Failed to create the session. Try again.');
    } finally {
      setIsSubmitting(false);
    }
  };

  const saveDeadline = async (event: React.FormEvent, session: Session) => {
    event.preventDefault();
    if (isSavingDeadline) return;
    const deadline = parseSydneyDateTime(editedDeadline);
    if (!deadline) {
      setEditDeadlineError('Choose a valid Sydney date and time. This clock time does not exist.');
      return;
    }
    const start = session.starts_at
      ? new Date(session.starts_at)
      : fromZonedTime(`${session.session_date.slice(0, 10)}T${session.start_time}`, 'Australia/Sydney');
    if (deadline < new Date() || deadline > start) {
      setEditDeadlineError('Choose a future deadline at or before the session starts.');
      return;
    }
    setEditDeadlineError('');
    setIsSavingDeadline(true);
    try {
      const updated = await api.updateSession(session.id, { rsvp_deadline: deadline.toISOString() });
      setSessions(previous => previous.map(item => item.id === updated.id ? { ...item, ...updated } : item));
      setEditingDeadlineId(null);
    } catch (error) {
      const response = error as { response?: { data?: { error?: string } } };
      setEditDeadlineError(response.response?.data?.error || 'Failed to save the RSVP deadline. Try again.');
    } finally {
      setIsSavingDeadline(false);
    }
  };

  const handleDelete = async (id: string) => {
    if (!confirm('Delete this unused session? Members will not receive a cancellation announcement. Use Cancel Session to notify everyone.')) return;
    setSessionError('');
    setDeletingId(id);
    try {
      await api.deleteSession(id);
      setSessions(prev => prev.filter(s => s.id !== id));
    } catch (error) {
      setSessionError((error as { response?: { data?: { error?: string } } })?.response?.data?.error || 'Could not delete the session. Please try again.');
    } finally {
      setDeletingId(null);
    }
  };

  const handleCancelSession = async () => {
    if (!cancellingSession || isCancelling) return;
    setIsCancelling(true);
    setCancelError('');
    try {
      const updated = await api.cancelSession(cancellingSession.id, cancelReason.trim());
      setSessions(prev => prev.map(s => s.id === updated.id ? { ...s, ...updated } : s));
      setCancellingSession(null);
      setCancelReason('');
    } catch (error) {
      setCancelError((error as { response?: { data?: { error?: string } } })?.response?.data?.error || 'Could not confirm the cancellation. Please try again.');
    } finally {
      setIsCancelling(false);
    }
  };

  const getRsvpCount = (session: Session) =>
    (session.rsvps?.filter(r => r.status === 'in').length || 0) +
    (session.guest_rsvps?.filter(r => r.status === 'in').length || 0);

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <button
          onClick={() => navigate('/admin')}
          className="flex items-center gap-2 text-slate-600 hover:text-slate-900"
        >
          <ArrowLeft className="w-5 h-5" />
          Back
        </button>
        <button
          onClick={() => setShowForm(!showForm)}
          className="bg-primary-600 text-white px-4 py-2 rounded-lg font-medium hover:bg-primary-700 transition-colors flex items-center gap-2"
        >
          <Plus className="w-5 h-5" />
          New Session
        </button>
      </div>

      <div>
        <h1 className="text-2xl font-bold text-slate-900 flex items-center gap-2">
          <Calendar className="w-7 h-7 text-primary-600" />
          Manage Sessions
        </h1>
      </div>

      {showForm && (
        <form onSubmit={handleSubmit} className="bg-white rounded-xl border border-slate-200 p-6 space-y-4">
          <h2 className="font-semibold text-slate-900 mb-4">Create New Session</h2>
          {createError && <p role="alert" className="text-sm text-red-700">{createError}</p>}

          {/* Session Type Radio Buttons */}
          <div>
            <span id="session-type-label" className="block text-sm font-medium text-slate-700 mb-2">Session Type *</span>
            <div role="radiogroup" aria-labelledby="session-type-label" className="flex gap-6">
              <label className="flex items-center gap-2 cursor-pointer">
                <input
                  type="radio"
                  name="session_type"
                  checked={!formData.is_recurring}
                  onChange={() => { setFormData({ ...formData, is_recurring: false }); setDeadlineError(''); }}
                  className="w-4 h-4 text-primary-600"
                />
                <span className="text-sm text-slate-700">One-off Session</span>
              </label>
              <label className="flex items-center gap-2 cursor-pointer">
                <input
                  type="radio"
                  name="session_type"
                  checked={formData.is_recurring}
                  onChange={() => { setFormData({ ...formData, is_recurring: true }); setDeadlineError(''); }}
                  className="w-4 h-4 text-primary-600"
                />
                <span className="text-sm text-slate-700">Recurring Weekly</span>
              </label>
            </div>
          </div>

          <div className="grid sm:grid-cols-2 gap-4">
            <div>
              <label htmlFor="session-date" className="block text-sm font-medium text-slate-700 mb-1">Date *</label>
              <input
                id="session-date"
                type="date"
                required
                value={formData.session_date}
                onChange={(e) => setFormData({ ...formData, session_date: e.target.value })}
                className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
              />
            </div>

            {formData.is_recurring && (
              <div>
                <label htmlFor="session-occurrences" className="block text-sm font-medium text-slate-700 mb-1">Number of Occurrences *</label>
                <select
                  id="session-occurrences"
                  value={formData.occurrences}
                  onChange={(e) => setFormData({ ...formData, occurrences: parseInt(e.target.value) })}
                  className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
                >
                  {[2, 3, 4, 5, 6, 7, 8, 10, 12].map((n) => (
                    <option key={n} value={n}>{n} weeks</option>
                  ))}
                </select>
              </div>
            )}

            <div>
              <label htmlFor="session-start-time" className="block text-sm font-medium text-slate-700 mb-1">Start Time *</label>
              <input
                id="session-start-time"
                type="time"
                required
                value={formData.start_time}
                onChange={(e) => setFormData({ ...formData, start_time: e.target.value })}
                className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
              />
            </div>

            <div>
              <label htmlFor="session-end-time" className="block text-sm font-medium text-slate-700 mb-1">End Time *</label>
              <input
                id="session-end-time"
                type="time"
                required
                value={formData.end_time}
                onChange={(e) => setFormData({ ...formData, end_time: e.target.value })}
                className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
              />
            </div>

            <div>
              <label htmlFor="session-courts" className="block text-sm font-medium text-slate-700 mb-1">Courts *</label>
              <select
                id="session-courts"
                value={formData.courts}
                onChange={(e) => setFormData({ ...formData, courts: parseInt(e.target.value) })}
                className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
              >
                <option value={1}>1 Court (Max 6 players)</option>
                <option value={2}>2 Courts (Max 10 players)</option>
                <option value={3}>3 Courts (Max 16 players)</option>
              </select>
            </div>
          </div>

          <div>
            <label htmlFor="session-description" className="block text-sm font-medium text-slate-700 mb-1">Description</label>
            <textarea
              id="session-description"
              value={formData.description}
              onChange={(e) => setFormData({ ...formData, description: e.target.value })}
              className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
              rows={2}
              placeholder="Optional description..."
            />
          </div>

          {/* RSVP Deadline */}
          <div>
            <label className="flex items-center gap-2 cursor-pointer mb-2">
              <input
                type="checkbox"
                checked={useCustomDeadline}
                onChange={(e) => setUseCustomDeadline(e.target.checked)}
                className="w-4 h-4 text-primary-600 rounded"
              />
              <span className="text-sm font-medium text-slate-700">Custom RSVP Deadline</span>
              <span className="text-xs text-slate-400">(default: {defaultDeadlineHours} hours before start)</span>
            </label>

            {useCustomDeadline && (
              <div className="grid sm:grid-cols-2 gap-4 pl-6">
                {formData.is_recurring ? (
                  <>
                    <div>
                      <label htmlFor="deadline-days-before" className="block text-sm font-medium text-slate-700 mb-1">Days Before Session</label>
                      <select
                        id="deadline-days-before"
                        value={deadlineDaysBefore}
                        onChange={(e) => setDeadlineDaysBefore(parseInt(e.target.value))}
                        className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
                      >
                        {[1, 2, 3, 4, 5, 6, 7].map((n) => (
                          <option key={n} value={n}>{n} day{n > 1 ? 's' : ''} before</option>
                        ))}
                      </select>
                    </div>
                    <div>
                      <label htmlFor="deadline-time" className="block text-sm font-medium text-slate-700 mb-1">Deadline Time (Sydney time)</label>
                      <input
                        id="deadline-time"
                        type="time"
                        value={deadlineTime}
                        onChange={(e) => setDeadlineTime(e.target.value)}
                        className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
                      />
                    </div>
                  </>
                ) : (
                  <div className="sm:col-span-2">
                    <label htmlFor="deadline-datetime" className="block text-sm font-medium text-slate-700 mb-1">Deadline Date & Time (Sydney time)</label>
                    <input
                      id="deadline-datetime"
                      type="datetime-local"
                      required
                      value={deadlineDatetime}
                      onChange={(e) => setDeadlineDatetime(e.target.value)}
                      className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
                    />
                  </div>
                )}
              </div>
            )}

            {deadlineError && (
              <p className="text-sm text-red-600 mt-1 pl-6">{deadlineError}</p>
            )}
          </div>

          <div className="flex gap-3 pt-2">
            <button
              type="submit"
              disabled={isSubmitting}
              className="bg-primary-600 text-white px-6 py-2 rounded-lg font-medium hover:bg-primary-700 transition-colors disabled:opacity-50 flex items-center gap-2"
            >
              {isSubmitting && <Loader2 className="w-4 h-4 animate-spin" />}
              Create Session
            </button>
            <button
              type="button"
              onClick={() => setShowForm(false)}
              className="px-6 py-2 rounded-lg font-medium text-slate-600 hover:bg-slate-100 transition-colors"
            >
              Cancel
            </button>
          </div>
        </form>
      )}

      {isLoading ? (
        <div className="bg-white rounded-xl border border-slate-200 p-8 flex items-center justify-center">
          <Loader2 className="w-8 h-8 text-primary-600 animate-spin" />
        </div>
      ) : sessions.length === 0 ? (
        <div className="bg-white rounded-xl border border-slate-200 p-8 text-center">
          <Calendar className="w-12 h-12 text-slate-300 mx-auto mb-4" />
          <p className="text-slate-600">No sessions created yet</p>
          <p className="text-sm text-slate-500 mt-1">Click "New Session" to create one</p>
        </div>
      ) : (
        <div className="space-y-3">
          {sessions.map((session) => (
            <div
              key={session.id}
              className="bg-white rounded-xl border border-slate-200 p-4 flex flex-wrap items-center justify-between gap-3"
            >
              <div className="flex-1">
                <div className="flex items-center gap-2 mb-1">
                  <h3 className="font-medium text-slate-900">{session.title}</h3>
                  {session.status === 'cancelled' && <Badge variant="danger">Cancelled</Badge>}
                  {session.is_recurring && <Badge variant="info">Recurring</Badge>}
                </div>
                <p className="text-sm text-slate-600">
                  {format(parseISO(session.session_date), 'EEE, d MMM yyyy')} | {formatSessionTimeRange(session.start_time, session.end_time, timeFormat)}
                </p>
                <p className="text-sm text-slate-500">
                  {getRsvpCount(session)} / {session.max_players} players | {session.courts} court{session.courts > 1 ? 's' : ''}
                </p>
                <p className="mt-1 text-sm text-slate-600">
                  RSVP closes: {formatInTimeZone(session.rsvp_deadline, 'Australia/Sydney', `d MMM yyyy 'at' ${timeFormat === '12h' ? 'h:mm a' : 'HH:mm'}`)} (Sydney)
                </p>
                {session.status === 'cancelled' && session.cancellation_reason && (
                  <p className="text-sm text-red-600 mt-1">
                    Reason: {session.cancellation_reason}
                  </p>
                )}
              </div>
              <div className="flex items-center gap-2">
                {session.status !== 'cancelled' && editingDeadlineId !== session.id && (
                  <button type="button" aria-label="Edit RSVP deadline" title="Edit RSVP deadline"
                    disabled={isSavingDeadline}
                    onClick={() => {
                      setEditingDeadlineId(session.id);
                      setEditedDeadline(formatInTimeZone(session.rsvp_deadline, 'Australia/Sydney', "yyyy-MM-dd'T'HH:mm"));
                      setEditDeadlineError('');
                    }}
                    className="rounded-lg p-2 text-primary-600 hover:bg-primary-50">
                    <Pencil className="h-5 w-5" aria-hidden="true" />
                  </button>
                )}
                {session.status !== 'cancelled' && (
                  <button
                    onClick={(event) => {
                      cancelTrigger.current = event.currentTarget;
                      setCancelError('');
                      setCancellingSession(session);
                    }}
                    className="p-2 text-amber-600 hover:bg-amber-50 rounded-lg transition-colors"
                    title="Cancel Session"
                  >
                    <XCircle className="w-5 h-5" aria-hidden="true" />
                    <span className="sr-only">Cancel Session</span>
                  </button>
                )}
                {session.status !== 'cancelled' && !session.rsvps?.length && !session.guest_rsvps?.length && <button
                  onClick={() => handleDelete(session.id)}
                  disabled={deletingId === session.id}
                  className="p-2 text-red-600 hover:bg-red-50 rounded-lg transition-colors disabled:opacity-50"
                  title="Delete"
                >
                  {deletingId === session.id ? (
                    <Loader2 className="w-5 h-5 animate-spin" />
                  ) : (
                    <Trash2 className="w-5 h-5" />
                  )}
                </button>}
              </div>
              {editingDeadlineId === session.id && (
                <form onSubmit={(event) => saveDeadline(event, session)} className="w-full border-t border-slate-200 pt-3">
                  <label htmlFor={`deadline-${session.id}`} className="mb-1 block text-sm font-medium text-slate-700">RSVP deadline (Sydney time)</label>
                  <input id={`deadline-${session.id}`} type="datetime-local" required autoFocus
                    value={editedDeadline} onChange={(event) => setEditedDeadline(event.target.value)}
                    disabled={isSavingDeadline}
                    className="w-full rounded-lg border border-slate-300 px-3 py-2 sm:max-w-xs" />
                  <p className="mt-1 text-xs text-slate-500">This change applies to this session only.</p>
                  {editDeadlineError && <p role="alert" className="mt-2 text-sm text-red-700">{editDeadlineError}</p>}
                  <div className="mt-3 flex gap-3">
                    <button type="submit" disabled={isSavingDeadline} className="rounded-lg bg-primary-600 px-4 py-2 text-sm font-medium text-white disabled:opacity-50">
                      {isSavingDeadline ? 'Saving...' : 'Save deadline'}
                    </button>
                    <button type="button" disabled={isSavingDeadline} onClick={() => setEditingDeadlineId(null)} className="rounded-lg px-4 py-2 text-sm text-slate-600">Cancel edit</button>
                  </div>
                </form>
              )}
            </div>
          ))}
        </div>
      )}

      {sessionError && <p role="alert" className="text-sm text-red-700">{sessionError}</p>}

      {/* Cancel Session Modal */}
      {cancellingSession && (
        <div className="fixed inset-0 bg-black/50 flex items-center justify-center p-4 z-50">
          <div role="dialog" aria-modal="true" aria-labelledby="cancel-session-heading"
            onKeyDown={(event) => {
              if (event.key === 'Escape') { event.preventDefault(); closeCancellation(); }
              if (event.key === 'Tab') {
                const controls = event.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled), textarea:not(:disabled)');
                const first = controls[0];
                const last = controls[controls.length - 1];
                if (!first) { event.preventDefault(); return; }
                if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
                if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
              }
            }}
            className="bg-white rounded-xl max-w-md w-full max-h-[90vh] overflow-y-auto p-6">
            <div className="flex items-center justify-between mb-4">
              <h3 id="cancel-session-heading" className="text-lg font-semibold text-slate-900">Cancel Session</h3>
              <button
                onClick={closeCancellation}
                disabled={isCancelling}
                aria-label="Close cancellation"
                className="p-1 text-slate-400 hover:text-slate-600"
              >
                <X className="w-5 h-5" />
              </button>
            </div>

            <p className="text-slate-600 mb-4">
              Are you sure you want to cancel "{cancellingSession.title}" on{' '}
              {format(parseISO(cancellingSession.session_date), 'EEE, d MMM yyyy')}?
            </p>

            <p className="text-sm text-slate-600 mb-4">
              All approved members will receive a cancellation notice in the app.
              Email and push follow their notification settings.
              {cancellingSession.is_recurring || cancellingSession.recurring_parent_id ? ' Only this date will be cancelled.' : ''}
            </p>
            {cancelError && <p role="alert" className="mb-4 rounded-lg bg-red-50 p-3 text-sm text-red-700">{cancelError}</p>}
            <div className="mb-4">
              <label htmlFor="cancellation-reason" className="block text-sm font-medium text-slate-700 mb-1">
                Reason for cancellation (optional)
              </label>
              <textarea
                id="cancellation-reason"
                ref={cancelReasonInput}
                maxLength={1000}
                disabled={isCancelling}
                value={cancelReason}
                onChange={(e) => setCancelReason(e.target.value)}
                className="w-full px-4 py-2 rounded-lg border border-slate-300 focus:outline-none focus:ring-2 focus:ring-primary-500"
                rows={3}
                placeholder="e.g., Court unavailable, Not enough players..."
              />
            </div>

            <div className="flex gap-3">
              <button
                onClick={handleCancelSession}
                disabled={isCancelling}
                className="flex-1 bg-red-600 text-white px-4 py-2 rounded-lg font-medium hover:bg-red-700 transition-colors disabled:opacity-50 flex items-center justify-center gap-2"
              >
                {isCancelling && <Loader2 className="w-4 h-4 animate-spin" />}
                Cancel Session
              </button>
              <button
                onClick={closeCancellation}
                disabled={isCancelling}
                className="flex-1 px-4 py-2 rounded-lg font-medium text-slate-600 hover:bg-slate-100 transition-colors"
              >
                Keep Session
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
