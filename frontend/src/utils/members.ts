import type { PublicMember, User } from '../types';

/**
 * What the club calls a member: the nickname they chose, otherwise their first
 * name.
 *
 * Must stay in step with `models.User.DisplayName` on the backend, which names
 * ledger accounts and settlement lines by the same rule. Otherwise one person
 * appears under two names on the same screen.
 *
 * The rule is applied here, to the name and nickname in hand, so a record edited
 * in the browser shows its new name at once. The server's `display_name` is the
 * fallback for a member with neither: it is never an email address.
 */
export function displayName(user?: Pick<PublicMember, 'name' | 'nickname' | 'display_name'> | null): string {
  if (!user) return '';
  return user.nickname?.trim() || firstName(user.name) || user.display_name?.trim() || '';
}

/**
 * The leading word of a full name, falling back to the whole string when there
 * is nothing to split — a mononym is a first name.
 */
export function firstName(name: string): string {
  const trimmed = name.trim();
  return trimmed.split(' ')[0] || trimmed;
}

/**
 * True for a member an admin added who has never signed in.
 *
 * That is what makes their email still safe to correct. The server reports it
 * as `has_signed_in`; the sign-in identity itself is never sent to the browser.
 */
export function isPendingInvite(user: Pick<User, 'has_signed_in'>): boolean {
  return !user.has_signed_in;
}
