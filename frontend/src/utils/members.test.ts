import { describe, it, expect } from 'vitest';
import { displayName, firstName, isPendingInvite } from './members';

describe('displayName', () => {
  it('prefers the nickname the club gave them', () => {
    expect(displayName({ name: 'Priya Raman', nickname: 'Pri' })).toBe('Pri');
  });

  it("uses the server's display name for a member with no name or nickname", () => {
    expect(displayName({ name: '', nickname: '', display_name: 'Member' })).toBe('Member');
  });

  it('follows an edited nickname even when the display name in hand is older', () => {
    expect(displayName({ name: 'Priya Raman', nickname: 'Ace', display_name: 'Priya' })).toBe('Ace');
  });

  it('never shows an email address stored as a name or nickname', () => {
    expect(displayName({ name: 'first.last@example.com', nickname: '' })).toBe('first.last');
    expect(displayName({ name: 'Jo Bloggs', nickname: 'jo@example.com' })).toBe('jo');
    expect(displayName({ name: 'Jo Bloggs', nickname: '@handle' })).toBe('Jo');
    expect(displayName({ name: '@handle', nickname: '', display_name: 'Member' })).toBe('Member');
  });

  it('falls back to the first name, which is what people are called courtside', () => {
    expect(displayName({ name: 'Priya Raman', nickname: '' })).toBe('Priya');
  });

  it('treats a whitespace-only nickname as absent', () => {
    expect(displayName({ name: 'Priya Raman', nickname: '   ' })).toBe('Priya');
  });

  it('leaves a mononym whole, since it is already a first name', () => {
    expect(displayName({ name: 'Ronaldinho', nickname: '' })).toBe('Ronaldinho');
  });

  it('agrees with the backend on middle names and stray whitespace', () => {
    expect(displayName({ name: 'Anna Maria de Souza', nickname: '' })).toBe('Anna');
    expect(displayName({ name: '  Wei Zhang ', nickname: '' })).toBe('Wei');
  });

  it('renders nothing for a missing user, so a partial RSVP does not print "undefined"', () => {
    expect(displayName(null)).toBe('');
    expect(displayName(undefined)).toBe('');
  });
});

describe('firstName', () => {
  it('takes the leading word', () => {
    expect(firstName('Priya Raman')).toBe('Priya');
  });

  it('returns the whole string when there is nothing to split', () => {
    expect(firstName('Ronaldinho')).toBe('Ronaldinho');
    expect(firstName('')).toBe('');
  });
});

describe('isPendingInvite', () => {
  it('recognises a member who has not signed in yet', () => {
    expect(isPendingInvite({ has_signed_in: false })).toBe(true);
  });

  it('does not mistake a signed-in member for one', () => {
    expect(isPendingInvite({ has_signed_in: true })).toBe(false);
  });
});
