import type { CorrectionChange } from '../../types';

/** A change moves a member when their share or what they paid differs. */
export function paidChanged(change: CorrectionChange): boolean {
  return (change.old_paid_cents ?? 0) !== (change.new_paid_cents ?? 0);
}

export function memberChanged(change: CorrectionChange): boolean {
  return change.old_cents !== change.new_cents || paidChanged(change);
}
