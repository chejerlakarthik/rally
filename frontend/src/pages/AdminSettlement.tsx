import { useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { AlertTriangle, Loader2, Plus } from 'lucide-react';
import { api } from '../services/api';
import ParticipantRow, { type EditableLine } from '../components/settlement/ParticipantRow';
import SettlementBreakdown from '../components/settlement/SettlementBreakdown';
import CancelUnplayedSession, { CancelledSessionNotice } from '../components/settlement/CancelUnplayedSession';
import AmendChanges from '../components/money/AmendChanges';
import { REASON_MAX, reasonError, useRequestId } from '../components/money/correction';
import { centsToInput, formatCents, parseDollarsToCents } from '../components/money/format';
import { useSubmissionId } from '../hooks/useSubmissionId';
import { displayName } from '../utils/members';
import type { AmendPreview, AmendSeed, ApiError, PlayerBalance, Session, SettlementInput, SettlementPreview, AdminMember } from '../types';

/** Amend mode: the form opens with a live settlement's recorded values. */
export interface SettlementAmend {
  transactionId: string;
  seed: NonNullable<AmendSeed['settlement']>;
}

const RATE = /^\d+(?:\.\d{0,2})?$/;

/** The shortfall the server reports when the bag cannot cover the night. */
interface StockShortfall {
  required_units: number;
  available_units: number;
}

function readApiError(err: unknown): ApiError | null {
  const response = (err as { response?: { data?: ApiError } })?.response;
  return response?.data?.code ? response.data : null;
}

async function seedSettlement(sessionId: string) {
  try {
    return { seeded: await api.previewSettlement(sessionId, { per_hour: true }), shortage: null };
  } catch (err) {
    const failure = readApiError(err);
    if (failure?.code !== 'shuttle_stock_short') throw err;
    // Load RSVP lines even when stock cannot cover the estimate.
    return {
      seeded: await api.previewSettlement(sessionId, { per_hour: true, actual_shuttles: 0 }),
      shortage: failure.details as unknown as StockShortfall,
    };
  }
}

export default function AdminSettlement() {
  const { id: sessionId } = useParams<{ id: string }>();
  return <SettlementForm key={sessionId} sessionId={sessionId} />;
}

export function SettlementForm({ sessionId, amend }: { sessionId?: string; amend?: SettlementAmend }) {
  const navigate = useNavigate();
  const seedInput = amend?.seed.input;

  const [members, setMembers] = useState<PlayerBalance[]>([]);
  const [session, setSession] = useState<Session | null>(null);
  const [lines, setLines] = useState<EditableLine[]>([]);
  const [countOverride, setCountOverride] = useState<string | null>(null);
  const [estimatedCount, setEstimatedCount] = useState(0);
  const [reviewMessage, setReviewMessage] = useState<string | null>(null);
  const [revision, setRevision] = useState(0);
  const invalidCount = countOverride !== null && (!/^\d+$/.test(countOverride) || Number(countOverride) > 200);
  const [extraHours, setExtraHours] = useState(0);
  // An amend opens with the recorded rates, never today's club defaults.
  const [extraRateOverride, setExtraRateOverride] = useState(
    seedInput?.extra_rate_cents !== undefined ? centsToInput(seedInput.extra_rate_cents) : ''
  );
  const extraRateCents = parseDollarsToCents(extraRateOverride);
  const hasExtraRateOverride = extraHours > 0 && extraRateOverride !== '';
  const invalidExtraRate = extraHours > 0 && (amend ? true : hasExtraRateOverride) && (
    !RATE.test(extraRateOverride) || !Number.isSafeInteger(extraRateCents)
  );
  const [baseRate, setBaseRate] = useState(
    seedInput?.base_rate_cents !== undefined ? centsToInput(seedInput.base_rate_cents) : ''
  );
  const baseRateCents = parseDollarsToCents(baseRate);
  const invalidBaseRate = !!amend && seedInput?.base_rate_cents !== undefined && (!RATE.test(baseRate) || !Number.isSafeInteger(baseRateCents));
  const [preview, setPreview] = useState<SettlementPreview | null>(null);
  const [amendPreview, setAmendPreview] = useState<AmendPreview | null>(null);
  const [amendNotice, setAmendNotice] = useState<string | null>(null);
  const [reason, setReason] = useState('');
  const [reasonProblem, setReasonProblem] = useState<string | null>(null);
  const requestIdFor = useRequestId();

  const [isLoading, setIsLoading] = useState(true);
  // The seed request already returns a costed preview, so the first run of the
  // refresh effect would be an identical second request on open.
  const hasSeeded = useRef(false);
  const [isSettling, setIsSettling] = useState(false);
  const [shortfall, setShortfall] = useState<StockShortfall | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [reviewingCancellation, setReviewingCancellation] = useState(false);
  const [cancelledSessionId, setCancelledSessionId] = useState<string | null>(null);

  const [baseSlots, setBaseSlots] = useState(0);
  const hours = Array.from({ length: baseSlots + Math.ceil(extraHours) }, (_, i) => i + 1);

  const hasEmptyRow = lines.some(line => line.hours_played.length === 0);

  const input = useMemo<SettlementInput>(
    () => ({
      per_hour: true,
      // An amend sends every recorded rate back, so nothing falls to club defaults.
      ...(seedInput?.base_hours !== undefined && { base_hours: seedInput.base_hours }),
      ...(seedInput?.base_rate_cents !== undefined && !invalidBaseRate && { base_rate_cents: baseRateCents }),
      ...(seedInput?.shuttles_per_hour !== undefined && { shuttles_per_hour: seedInput.shuttles_per_hour }),
      extra_hours: extraHours,
      ...(hasExtraRateOverride && !invalidExtraRate && { extra_rate_cents: extraRateCents }),
      ...(countOverride !== null && { actual_shuttles: Number(countOverride) }),
      lines: lines.map(({ user_id, guest_name, hours_played, comped }) => ({
        user_id,
        guest_name,
        hours_played,
        in_base: hours_played.some(hour => hour <= baseSlots),
        in_extra: hours_played.some(hour => hour > baseSlots),
        comped,
      })),
    }),
    [lines, extraHours, baseSlots, countOverride, hasExtraRateOverride, invalidExtraRate, extraRateCents, seedInput, invalidBaseRate, baseRateCents]
  );

  // Seed the form from the session's RSVPs, which is what the server would
  // default to anyway.
  useEffect(() => {
    if (!sessionId) return;
    setIsLoading(true);
    setReviewingCancellation(false);
    setSession(null);
    let active = true;

    if (amend) {
      (async () => {
        try {
          // The admin roll also names members removed since, who may stay on an amend.
          const [balances, roster] = await Promise.all([
            api.listBalances(),
            api.adminListMembers().catch((): AdminMember[] => []),
          ]);
          if (!active) return;
          setMembers(balances);
          const recorded = amend.seed.input;
          const baseCount = Math.ceil(recorded.base_hours ?? 0);
          const extra = recorded.extra_hours ?? 0;
          const nameOf = (userId: string) => balances.find((m) => m.user_id === userId)?.name
            || displayName(roster.find((m) => m.id === userId)) || 'Former member';
          setBaseSlots(baseCount);
          setExtraHours(extra);
          setLines((recorded.lines ?? []).map((line) => ({
            user_id: line.user_id,
            name: line.name || nameOf(line.user_id),
            guest_name: line.guest_name || undefined,
            hours_played: line.hours_played?.length ? line.hours_played : [
              ...(line.in_base ? Array.from({ length: baseCount }, (_, i) => i + 1) : []),
              ...(line.in_extra ? Array.from({ length: Math.ceil(extra) }, (_, i) => baseCount + i + 1) : []),
            ],
            comped: line.comped,
          })));
          if (recorded.actual_shuttles !== undefined) {
            setEstimatedCount(recorded.actual_shuttles);
            setCountOverride(String(recorded.actual_shuttles));
          }
          // The seed is not a preview, so the first refresh must run.
          hasSeeded.current = false;
        } catch (err) {
          if (!active) return;
          setError(readApiError(err)?.message ?? 'Could not open this settlement for amending.');
        } finally {
          if (active) setIsLoading(false);
        }
      })();
      return () => { active = false; };
    }

    (async () => {
      try {
        const [balances, { seeded, shortage }] = await Promise.all([
          api.listBalances(),
          seedSettlement(sessionId),
          api.getSession(sessionId).then(data => { if (active) setSession(data.session); }),
        ]);
        if (!active) return;
        setMembers(balances);
        const baseCount = Math.ceil(seeded.bands.base.hours);
        setBaseSlots(baseCount);
        setLines(
          seeded.lines.map((line) => ({
            user_id: line.user_id,
            name: line.name ?? '',
            guest_name: line.guest_name,
            hours_played: line.hours_played ?? Array.from({ length: baseCount }, (_, i) => i + 1),
            comped: line.comped,
          }))
        );
        setEstimatedCount(shortage?.required_units ?? seeded.totals.shuttle_units);
        setShortfall(shortage);
        setPreview(shortage || seeded.roster_needs_review ? null : seeded);
        if (seeded.roster_needs_review) {
          setError('This roster includes a former or unapproved member. Remove their lines or add the guest again with an approved payer before settling.');
        }
        hasSeeded.current = true;
      } catch (err) {
        if (!active) return;
        const apiError = readApiError(err);
        setError(apiError?.message ?? 'Could not open this session for settling.');
      } finally {
        if (active) setIsLoading(false);
      }
    })();
    return () => { active = false; };
  }, [sessionId, amend]);

  // Re-cost on every change, so what is on screen is what settling will post.
  useEffect(() => {
    if (isLoading) return;
    if (hasSeeded.current) {
      hasSeeded.current = false;
      return;
    }
    setPreview(null);
    setAmendPreview(null);
    setAmendNotice(null);
    setShortfall(null);
    // A row with no hours is flagged on the row itself; previewing it would
    // only return an error that does not say which row is wrong.
    if (!sessionId || !lines.length || invalidCount || invalidExtraRate || invalidBaseRate || hasEmptyRow) return;
    setError(null);

    let active = true;
    const request: Promise<SettlementPreview | null> = amend
      ? api.previewAmend(amend.transactionId, { settlement: input }).then(next => {
        if (active) setAmendPreview(next);
        return next.settlement_preview ?? null;
      })
      : api.previewSettlement(sessionId, input);
    request.then(next => {
      if (!active) return;
      setPreview(next);
      if (countOverride === null && next) setEstimatedCount(next.totals.shuttle_units);
    }).catch(err => {
      if (!active) return;
      const failure = readApiError(err);
      if (failure?.code === 'no_change') {
        setAmendNotice('Nothing has changed yet. Change a value to see the new charges.');
      } else if (failure?.code === 'shuttle_stock_short') {
        const shortage = failure.details as unknown as StockShortfall;
        setShortfall(shortage);
        if (countOverride === null) setEstimatedCount(shortage.required_units);
      } else {
        setError(failure?.message ?? 'Could not work out what this session cost.');
      }
    });
    return () => { active = false; };
  }, [isLoading, sessionId, amend, input, lines.length, invalidCount, invalidExtraRate, invalidBaseRate, hasEmptyRow, countOverride, revision]);

  const updateLine = (index: number, next: EditableLine) =>
    setLines((current) => current.map((line, i) => (i === index ? next : line)));

  const removeLine = (index: number) =>
    setLines((current) => current.filter((_, i) => i !== index));

  const addMember = (userId: string) => {
    const member = members.find((m) => m.user_id === userId);
    if (!member) return;
    setLines((current) => [
      ...current,
      {
        user_id: member.user_id,
        name: member.name,
        profile_picture: member.profile_picture,
        hours_played: hours,
        comped: false,
      },
    ]);
  };

  const addGuest = (hostId: string, guestName: string) => {
    const host = members.find((m) => m.user_id === hostId);
    if (!host || !guestName.trim()) return;
    setLines((current) => [
      ...current,
      {
        user_id: host.user_id,
        name: host.name,
        guest_name: guestName.trim(),
        hours_played: hours,
        comped: false,
      },
    ]);
  };

  const handleSettle = async () => {
    if (!sessionId || !preview || invalidExtraRate) return;

    setIsSettling(true);
    setError(null);
    try {
      await api.settleSession(sessionId, { ...input, expected_preview: preview.fingerprint });
      navigate('/sessions');
    } catch (err) {
      const apiError = readApiError(err);
      if (apiError?.code === 'preview_changed') {
        setReviewMessage('Costs changed. Review the new amounts before settling.');
        setRevision(current => current + 1);
      } else if (apiError?.code === 'shuttle_stock_short') {
        setPreview(null);
        setShortfall(apiError.details as unknown as StockShortfall);
      } else {
        setError(apiError?.message ?? 'Could not settle this session.');
      }
    } finally {
      setIsSettling(false);
    }
  };

  const handleAmend = async () => {
    if (!amend || !amendPreview || isSettling) return;
    const problem = reasonError(reason);
    setReasonProblem(problem);
    if (problem) return;
    const body = { settlement: input, reason: reason.trim() };
    setIsSettling(true);
    setError(null);
    setReviewMessage(null);
    try {
      await api.amendTransaction(amend.transactionId, {
        ...body,
        // A retry of the same reviewed amend reuses its ID, so it posts once.
        request_id: requestIdFor({ ...body, fingerprint: amendPreview.fingerprint }),
        expected_fingerprint: amendPreview.fingerprint,
      });
      window.dispatchEvent(new Event('rally:balances-changed'));
      navigate(`/sessions/${amend.seed.session_id}/settlement`);
    } catch (err) {
      const apiError = readApiError(err);
      if (apiError?.code === 'stale_preview') {
        setReviewMessage('Costs changed. Review the new amounts before amending.');
        setRevision(current => current + 1);
      } else if (apiError?.code === 'not_current') {
        // Someone else amended or reversed it: this version can no longer be amended.
        setAmendPreview(null);
        setError(apiError.message ?? 'This settlement was changed by someone else. Open it again from the ledger.');
      } else if (apiError?.code === 'shuttle_stock_short') {
        setPreview(null);
        setAmendPreview(null);
        setShortfall(apiError.details as unknown as StockShortfall);
      } else {
        setError(apiError?.message ?? 'Could not amend this settlement. Check your connection, then try again.');
      }
    } finally {
      setIsSettling(false);
    }
  };

  if (isLoading) {
    return (
      <div className="card p-8 flex items-center justify-center">
        <Loader2 className="w-8 h-8 text-primary-600 animate-spin" />
      </div>
    );
  }

  if (sessionId && (cancelledSessionId === sessionId || session?.status === 'cancelled')) return <CancelledSessionNotice sessionId={sessionId} />;

  return (
    <div className="space-y-6">
      {amend ? (
        <div>
          <h1 className="text-lg font-semibold text-slate-900">Amend settlement</h1>
          <p className="mt-0.5 text-sm text-slate-600">{amend.seed.session_title}</p>
          <p className="mt-2 text-sm text-slate-500">
            The form opens with the recorded values. Each change previews the new charges. Members whose charge changes are notified.
          </p>
        </div>
      ) : <h1 className="text-lg font-semibold text-slate-900">Settle this session</h1>}

      {!amend && session && <CancelUnplayedSession key={session.id} sessionId={session.id} title={session.title} disabled={isSettling} onReviewChange={setReviewingCancellation} onCancelled={() => setCancelledSessionId(session.id)} />}

      {!reviewingCancellation && <>

      {error && (
        <div className="rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-700">
          {error}
        </div>
      )}

      {reviewMessage && <p role="status">{reviewMessage}</p>}
      {amendNotice && <p role="status" className="rounded-lg bg-slate-50 p-3 text-sm text-slate-600">{amendNotice}</p>}

      {shortfall && (
        <ShuttleShortfallPrompt
          shortfall={shortfall}
          onRecorded={() => setRevision(current => current + 1)}
        />
      )}

      <div className="card p-4 space-y-3">
        {amend && seedInput?.base_rate_cents !== undefined && <div className="space-y-2">
          <label className="label" htmlFor="base-court-rate">Court rate for standard hours ($/hour)</label>
          <input id="base-court-rate" className="input" type="text" inputMode="decimal" value={baseRate}
            aria-invalid={invalidBaseRate} disabled={isSettling}
            onChange={event => setBaseRate(event.target.value)} />
          {invalidBaseRate && <p role="alert">Enter a court rate of $0 or more, with at most two decimal places.</p>}
        </div>}
        <label className="label" htmlFor="extra-hours">Did you play on?</label>
        <select
          id="extra-hours"
          className="input"
          value={extraHours}
          onChange={(e) => {
            const nextExtra = Number(e.target.value);
            setExtraHours(nextExtra);
            // The estimate depends on the session length, so a count typed
            // against the old length is cleared rather than kept silently.
            // An amend keeps its count: it is always an actual-count settlement.
            if (!amend || seedInput?.actual_shuttles === undefined) setCountOverride(null);
            // Ticking everyone in by default when an extension is added is the
            // common case; the admin unticks whoever went home.
            setLines(current => current.map(line => ({
              ...line,
              hours_played: [
                ...line.hours_played.filter(hour => hour <= baseSlots + nextExtra),
                ...Array.from({ length: Math.max(0, nextExtra - extraHours) }, (_, i) => hours.length + i + 1),
              ],
            })));
          }}
        >
          <option value={0}>No — standard hours only</option>
          <option value={1}>Yes — one extra hour</option>
          <option value={2}>Yes — two extra hours</option>
          {![0, 1, 2].includes(extraHours) && <option value={extraHours}>Yes — {extraHours} extra hours</option>}
        </select>
        {extraHours > 0 && <div className="space-y-2">
          <label className="label" htmlFor="extra-court-rate">Extra-hour court rate ($/hour)</label>
          <input id="extra-court-rate" className="input" type="text" inputMode="decimal"
            placeholder={amend ? undefined : 'Use club default'} value={extraRateOverride}
            aria-invalid={invalidExtraRate} aria-describedby="extra-court-rate-help"
            disabled={isSettling}
            // The refresh effect clears the preview when the parsed rate changes.
            // "29." and "29.00" are the same rate, so the preview still holds.
            onChange={event => setExtraRateOverride(event.target.value)} />
          <p id="extra-court-rate-help" className="text-xs text-slate-500">
            {amend
              ? 'The rate recorded for this settlement. Change it to recost each extra hour.'
              : 'Leave blank to use the club default. An override applies to each extra hour for this session only.'}
          </p>
          {invalidExtraRate && <p role="alert">Enter a court rate of $0 or more, with at most two decimal places.</p>}
        </div>}
        <label className="label" htmlFor="shuttles-used">Shuttles used</label>
        <input id="shuttles-used" className="input" type="number" min="0" max="200" step="1"
          value={countOverride ?? estimatedCount} aria-invalid={invalidCount}
          onChange={event => {
            // Typing the estimate back means "use the estimate": the counted
            // path costs differently, so an unchanged number must not switch to it.
            const value = event.target.value;
            setCountOverride(amend && seedInput?.actual_shuttles !== undefined
              ? value
              : value === String(estimatedCount) ? null : value);
          }} />
        {invalidCount && <p role="alert">Enter a whole shuttle count from 0 to 200.</p>}
      </div>

      <div>
        <h2 className="text-sm font-semibold text-slate-900 mb-2">Who played</h2>
        <ul
          aria-label="Participants"
          className="rounded-xl border border-slate-200 bg-white divide-y divide-slate-100"
        >
          {lines.map((line, index) => (
            <ParticipantRow
              key={`${line.user_id}-${line.guest_name ?? ''}-${index}`}
              line={line}
              costed={preview?.lines[index]}
              hours={hours}
              onChange={(next) => updateLine(index, next)}
              onRemove={() => removeLine(index)}
            />
          ))}
          {lines.length === 0 && (
            <li className="px-4 py-6 text-center text-sm text-slate-500">
              Nobody on this session yet.
            </li>
          )}
        </ul>
      </div>

      <AddParticipant members={members} onAddMember={addMember} onAddGuest={addGuest} />

      {preview && (
        <div>
          <h2 className="text-sm font-semibold text-slate-900 mb-2">What it comes to</h2>
          <SettlementBreakdown preview={preview} actualShuttles={input.actual_shuttles} />
        </div>
      )}

      {amend && amendPreview && (
        <div className="card p-4">
          <h2 className="text-sm font-semibold text-slate-900 mb-3">What changes</h2>
          <AmendChanges preview={amendPreview} noun="charge" assets={['court_credit', 'shuttle_stock']} />
        </div>
      )}

      {amend && (
        <div className="card p-4 space-y-2">
          <label className="label" htmlFor="amend-reason">Reason for the amend (required)</label>
          <textarea id="amend-reason" className="input min-h-20" rows={3} maxLength={REASON_MAX} value={reason}
            disabled={isSettling} aria-invalid={!!reasonProblem} aria-describedby="amend-reason-help"
            placeholder="Venue charged $29/h for the extra court."
            onChange={event => { setReason(event.target.value); setReasonProblem(null); }} />
          <p id="amend-reason-help" className="text-xs text-slate-500">Shown in the ledger and in each notice. {reason.trim().length}/{REASON_MAX.toLocaleString('en-AU')}</p>
          {reasonProblem && <p role="alert" className="text-sm text-red-700">{reasonProblem}</p>}
        </div>
      )}

      {amend ? (
        <button
          type="button"
          className="btn-primary w-full"
          disabled={!amendPreview || invalidExtraRate || invalidBaseRate || isSettling || lines.length === 0}
          onClick={handleAmend}
        >
          {isSettling ? 'Amending…' : 'Amend settlement'}
        </button>
      ) : <button
        type="button"
        className="btn-primary w-full"
        disabled={!preview || invalidExtraRate || isSettling || lines.length === 0}
        onClick={handleSettle}
      >
        {isSettling
          ? 'Settling…'
          : preview
            ? `Settle — charge ${formatCents(preview.totals.charged_cents)}`
            : 'Settle'}
      </button>}
      </>}
    </div>
  );
}

/**
 * Offer to record the shuttles the admin forgot to enter, without leaving the
 * form. Settlement refuses to run stock negative, so this is the way forward
 * rather than a dead end.
 */
function ShuttleShortfallPrompt({
  shortfall,
  onRecorded,
}: {
  shortfall: StockShortfall;
  onRecorded: () => void;
}) {
  const [units, setUnits] = useState('12');
  const [cost, setCost] = useState('50.00');
  const [isSaving, setIsSaving] = useState(false);
  // One ID per purchase, kept across retries: pressing Record again after a lost
  // reply returns the first purchase instead of adding a second tube to stock.
  const submission = useSubmissionId();

  const handleRecord = async () => {
    const amountCents = parseDollarsToCents(cost);
    const count = Number.parseInt(units, 10);
    if (!Number.isFinite(amountCents) || !Number.isInteger(count) || count <= 0) return;

    setIsSaving(true);
    try {
      await api.recordShuttlePurchase(count, amountCents, 'Recorded while settling', undefined, submission.idFor([count, amountCents]));
      submission.reset();
      onRecorded();
    } finally {
      setIsSaving(false);
    }
  };

  return (
    <div className="rounded-lg border border-secondary-300 bg-secondary-50 p-4 space-y-3">
      <div className="flex items-start gap-2">
        <AlertTriangle className="w-5 h-5 text-secondary-600 flex-shrink-0 mt-0.5" />
        <p className="text-sm text-secondary-900">
          This session uses {shortfall.required_units} shuttles but stock holds{' '}
          {shortfall.available_units}. Record the tube you have not entered yet and carry on.
        </p>
      </div>

      <div className="flex gap-2">
        <input
          className="input"
          type="number"
          min="1"
          value={units}
          onChange={(e) => setUnits(e.target.value)}
          aria-label="Shuttles bought"
        />
        <input
          className="input"
          type="number"
          step="0.01"
          min="0.01"
          value={cost}
          onChange={(e) => setCost(e.target.value)}
          aria-label="What they cost"
        />
        <button type="button" className="btn-secondary whitespace-nowrap" onClick={handleRecord} disabled={isSaving}>
          {isSaving ? 'Saving…' : 'Record'}
        </button>
      </div>
    </div>
  );
}

function AddParticipant({
  members,
  onAddMember,
  onAddGuest,
}: {
  members: PlayerBalance[];
  onAddMember: (userId: string) => void;
  onAddGuest: (hostId: string, guestName: string) => void;
}) {
  const [memberId, setMemberId] = useState('');
  const [hostId, setHostId] = useState('');
  const [guestName, setGuestName] = useState('');

  return (
    <div className="card p-4 space-y-4">
      <div>
        <label className="label" htmlFor="add-member">Add someone who turned up</label>
        <div className="flex gap-2">
          <select
            id="add-member"
            className="input"
            value={memberId}
            onChange={(e) => setMemberId(e.target.value)}
          >
            <option value="">Choose a member…</option>
            {members.map((m) => (
              <option key={m.user_id} value={m.user_id}>{m.name}</option>
            ))}
          </select>
          <button
            type="button"
            className="btn-outline whitespace-nowrap"
            disabled={!memberId}
            onClick={() => {
              onAddMember(memberId);
              setMemberId('');
            }}
          >
            <Plus className="w-4 h-4" />
          </button>
        </div>
      </div>

      <div>
        <label className="label" htmlFor="guest-name">Add a guest</label>
        <div className="flex gap-2">
          <input
            id="guest-name"
            className="input"
            placeholder="Guest name"
            value={guestName}
            onChange={(e) => setGuestName(e.target.value)}
          />
          <select
            className="input"
            value={hostId}
            onChange={(e) => setHostId(e.target.value)}
            aria-label="Charged to"
          >
            <option value="">Charged to…</option>
            {members.map((m) => (
              <option key={m.user_id} value={m.user_id}>{m.name}</option>
            ))}
          </select>
          <button
            type="button"
            className="btn-outline whitespace-nowrap"
            disabled={!hostId || !guestName.trim()}
            onClick={() => {
              onAddGuest(hostId, guestName);
              setGuestName('');
            }}
          >
            <Plus className="w-4 h-4" />
          </button>
        </div>
      </div>
    </div>
  );
}
