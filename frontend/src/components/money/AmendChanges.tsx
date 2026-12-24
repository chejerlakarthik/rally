import type { AmendPreview, AssetSnapshot } from '../../types';
import { memberChanged, paidChanged } from './correction-change';
import { formatCents } from './format';

type AssetKey = 'bank' | 'court_credit' | 'shuttle_stock';

/** A difference with its sign, so "+$0.25" reads as "pays more". */
function signedCents(cents: number): string {
  return `${cents > 0 ? '+' : ''}${formatCents(cents)}`;
}

/**
 * Before and after snapshots. The contract is `{ before, after }`; a per-field
 * `{ bank_cents: { before, after } }` shape is read too, so the screen does not
 * break on either reading of it.
 */
function snapshots(assets: unknown): { before: AssetSnapshot; after: AssetSnapshot } | null {
  if (!assets || typeof assets !== 'object') return null;
  const value = assets as Record<string, unknown>;
  if (value.before && value.after) return value as { before: AssetSnapshot; after: AssetSnapshot };
  const fields = ['bank_cents', 'court_credit_cents', 'shuttle_units', 'shuttle_value_cents'] as const;
  if (!fields.every((field) => value[field] && typeof value[field] === 'object')) return null;
  const pick = (side: 'before' | 'after') => Object.fromEntries(
    fields.map((field) => [field, Number((value[field] as Record<string, unknown>)[side] ?? 0)])
  ) as unknown as AssetSnapshot;
  return { before: pick('before'), after: pick('after') };
}

function Amount({ cents, units }: { cents: number; units?: number }) {
  const negative = cents < 0 || (units ?? 0) < 0;
  return (
    <span className={negative ? 'font-semibold text-red-700' : undefined}>
      {units !== undefined && <>{units} {Math.abs(units) === 1 ? 'shuttle' : 'shuttles'} · </>}
      {formatCents(cents)}
      {negative && <span className="ml-1 rounded bg-red-50 px-1.5 py-0.5 text-xs font-semibold text-red-800">Below zero</span>}
    </span>
  );
}

/**
 * What an amend changes: each member's old and new amount with the difference,
 * the total, and the club assets before and after. Negative results are marked
 * in red with a label, so they cannot be missed.
 */
export default function AmendChanges({ preview, noun, assets }: {
  preview: AmendPreview;
  /** "charge" for a session, "share" for a shared expense. */
  noun: 'charge' | 'share' | 'top-up';
  /** Asset rows to show. Rows not listed show only when they change. */
  assets: AssetKey[];
}) {
  const totalDifference = preview.new_total_cents - preview.old_total_cents;
  const snapshot = snapshots(preview.assets);
  const unchanged = totalDifference === 0 && !preview.changes.some(memberChanged);
  const rows: Array<{ key: AssetKey; label: string; before: { cents: number; units?: number }; after: { cents: number; units?: number } }> = snapshot ? [
    { key: 'bank' as const, label: 'Club bank', before: { cents: snapshot.before.bank_cents }, after: { cents: snapshot.after.bank_cents } },
    { key: 'court_credit' as const, label: 'Court credit', before: { cents: snapshot.before.court_credit_cents }, after: { cents: snapshot.after.court_credit_cents } },
    { key: 'shuttle_stock' as const, label: 'Shuttle stock', before: { cents: snapshot.before.shuttle_value_cents, units: snapshot.before.shuttle_units }, after: { cents: snapshot.after.shuttle_value_cents, units: snapshot.after.shuttle_units } },
  ].filter((row) => assets.includes(row.key) || row.before.cents !== row.after.cents || row.before.units !== row.after.units) : [];

  return (
    <section aria-label="Amend changes" className="space-y-4">
      <div className="flex flex-wrap items-baseline justify-between gap-2 border-b border-slate-100 pb-3">
        <span className="font-medium text-slate-900">Total</span>
        <span className="tabular-nums text-slate-900">
          {formatCents(preview.old_total_cents)} → <strong>{formatCents(preview.new_total_cents)}</strong>
          {totalDifference !== 0 && <span className="ml-2 text-sm text-slate-500">({signedCents(totalDifference)})</span>}
        </span>
      </div>
      {unchanged && <p role="status" className="rounded-lg bg-slate-50 p-3 text-sm text-slate-600">No member’s {noun} changes yet.</p>}
      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead><tr className="border-b border-slate-200 text-xs text-slate-500">
            <th scope="col" className="py-2 pr-3 text-left font-medium">Member</th>
            <th scope="col" className="whitespace-nowrap px-2 py-2 text-right font-medium">Old {noun}</th>
            <th scope="col" className="whitespace-nowrap px-2 py-2 text-right font-medium">New {noun}</th>
            <th scope="col" className="whitespace-nowrap py-2 pl-2 text-right font-medium">Difference</th>
          </tr></thead>
          <tbody className="divide-y divide-slate-100">
            {preview.changes.map((change, index) => {
              const difference = change.new_cents - change.old_cents;
              return (
                <tr key={`${change.user_id ?? change.member_name}-${index}`}>
                  <th scope="row" className="py-2 pr-3 text-left font-medium text-slate-700">
                    {change.member_name}
                    {paidChanged(change) && (
                      <span className="block text-xs font-normal text-slate-500 tabular-nums">
                        Paid {formatCents(change.old_paid_cents ?? 0)} → {formatCents(change.new_paid_cents ?? 0)}
                      </span>
                    )}
                  </th>
                  <td className="whitespace-nowrap px-2 py-2 text-right tabular-nums text-slate-500">{formatCents(change.old_cents)}</td>
                  <td className="whitespace-nowrap px-2 py-2 text-right tabular-nums text-slate-900">{formatCents(change.new_cents)}</td>
                  <td className={`whitespace-nowrap py-2 pl-2 text-right tabular-nums ${difference === 0 ? 'text-slate-400' : 'font-semibold text-slate-900'}`}>
                    {difference !== 0 ? signedCents(difference) : paidChanged(change) ? 'Paid changed' : 'No change'}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {rows.length > 0 && (
        <div>
          <h3 className="mb-2 text-sm font-semibold text-slate-900">Club assets</h3>
          <dl className="divide-y divide-slate-100 rounded-lg border border-slate-200 text-sm">
            {rows.map((row) => (
              <div key={row.key} className="flex flex-wrap items-baseline justify-between gap-2 px-3 py-2">
                <dt className="font-medium text-slate-700">{row.label}</dt>
                <dd className="tabular-nums text-slate-600">
                  <Amount {...row.before} /> → <Amount {...row.after} />
                </dd>
              </div>
            ))}
          </dl>
        </div>
      )}
    </section>
  );
}
