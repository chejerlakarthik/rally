import { formatCents } from '../money/format';
import type { SettlementPreview, SettlementRates } from '../../types';

interface SettlementBreakdownProps {
  preview: SettlementPreview;
  rates?: SettlementRates;
  actualShuttles?: number;
  /** Historical settlements show the rates they were costed at, not today's. */
  showRates?: boolean;
}

/**
 * What a night cost and how it was shared.
 *
 * Readable by any member, deliberately: the people in a split are the people
 * best placed to notice if it is wrong.
 */
export default function SettlementBreakdown({ preview, rates, showRates, actualShuttles = rates?.actual_shuttles }: SettlementBreakdownProps) {
  const { bands, totals, lines } = preview;
  const consumed = totals.court_cents + totals.shuttle_cents;

  // A guest's charge lands on the host's account, so a host who brought a guest
  // gets a total that includes it. It sits on that member's last line, which
  // keeps two members with the same display name apart and keeps the list one
  // item per charge line.
  const chargesByMember = new Map<string, { cents: number; hasGuest: boolean; lastIndex: number }>();
  lines.forEach((line, i) => {
    const charge = chargesByMember.get(line.user_id) ?? { cents: 0, hasGuest: false, lastIndex: i };
    charge.cents += line.amount_cents;
    charge.hasGuest ||= Boolean(line.guest_name);
    charge.lastIndex = i;
    chargesByMember.set(line.user_id, charge);
  });
  const memberTotalAt = (i: number) => {
    const charge = chargesByMember.get(lines[i].user_id);
    return charge?.hasGuest && charge.lastIndex === i ? charge.cents : null;
  };

  return (
    <div className="space-y-4">
      <div className="rounded-xl border border-slate-200 bg-white divide-y divide-slate-100">
        {preview.hour_bands ? preview.hour_bands.map((band, index) => (
          <BandRow key={index} label={`Hour ${index + 1}`} band={band} actualCount={actualShuttles !== undefined} />
        )) : <>
          <BandRow label="Standard hours" band={bands.base} actualCount={actualShuttles !== undefined} />
          {bands.extra && <BandRow label="Extra hour" band={bands.extra} actualCount={actualShuttles !== undefined} />}
        </>}

        <div className="flex items-baseline justify-between px-4 py-3">
          <span className="text-sm font-semibold text-slate-900">Total</span>
          <span className="text-sm font-semibold text-slate-900 tabular-nums">
            {formatCents(consumed)}
          </span>
        </div>
      </div>

      {actualShuttles !== undefined && !showRates && (
        <p className="text-xs text-slate-500">{actualShuttles} shuttles counted for the whole session</p>
      )}

      {totals.surplus_cents !== 0 && (
        <p className="text-xs text-slate-500 px-1">
          {formatCents(Math.abs(totals.surplus_cents))} covered by the club.
        </p>
      )}

      <ul className="rounded-xl border border-slate-200 bg-white divide-y divide-slate-100">
        {lines.map((line, i) => {
          const memberTotal = memberTotalAt(i);
          return (
            <li key={`${line.user_id}-${line.guest_name ?? ''}-${i}`} className="px-4 py-2.5">
              <div className="flex items-center gap-3">
                <span className="min-w-0 flex-1 break-words text-sm text-slate-800">
                  {line.name}{line.guest_name && <span className="text-slate-600"> (for guest {line.guest_name})</span>}
                </span>

                {(line.hours_played || bands.extra) && (
                  <span className="text-xs text-slate-400">{line.hours_played
                    ? `Hours ${line.hours_played.join(', ')}`
                    : [line.in_base && 'Standard hours', line.in_extra && 'Extra hours'].filter(Boolean).join(' + ')}</span>
                )}
                {line.comped && <span className="text-xs text-primary-600">comped</span>}

                <span className="text-sm font-medium text-slate-700 tabular-nums">
                  {formatCents(line.amount_cents)}
                </span>
              </div>
              {memberTotal !== null && (
                <div className="mt-1 flex justify-between gap-3 text-sm font-semibold text-slate-900">
                  <span>Total charge for {line.name}</span>
                  <span className="tabular-nums">{formatCents(memberTotal)}</span>
                </div>
              )}
            </li>
          );
        })}
      </ul>

      {showRates && rates && (
        <p className="text-xs text-slate-400 px-1">
          Costed at {formatCents(rates.base_rate_cents)}/hour
          {rates.extra_hours > 0 && <> and {formatCents(rates.extra_rate_cents)}/hour for the extra hour</>},
          {' '}{rates.actual_shuttles !== undefined ? `${rates.actual_shuttles} shuttles counted for the whole session` : `${rates.shuttles_per_hour} shuttles an hour`}. These are the rates in force at the time.
        </p>
      )}
    </div>
  );
}

function BandRow({ label, band, actualCount }: { label: string; band: SettlementPreview['bands']['base']; actualCount: boolean }) {
  if (!band) return null;

  return (
    <div className="px-4 py-3">
      <div className="flex items-baseline justify-between">
        <span className="text-sm font-medium text-slate-800">{label}</span>
        <span className="text-sm text-slate-800 tabular-nums">{formatCents(band.total_cents)}</span>
      </div>
      <p className="mt-0.5 text-xs text-slate-500">
        {band.hours}h court {formatCents(band.court_cents)} · {actualCount ? 'shuttle share' : `${band.shuttle_units} shuttles`}{' '}
        {formatCents(band.shuttle_cents)} · split {band.heads} ways
      </p>
    </div>
  );
}
