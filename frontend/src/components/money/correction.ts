import { useCallback, useRef } from 'react';

export const REASON_MAX = 1000;

// Control characters other than a newline. The server refuses them too.
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u0009\u000B-\u001F\u007F]/;

/**
 * The server's reason rule, checked first so the admin sees the problem before
 * a round trip: 1 to 1,000 characters after trimming, no control characters
 * except newlines.
 */
export function reasonError(reason: string): string | null {
  const trimmed = reason.trim();
  if (!trimmed) return 'Enter a reason. It is shown in the ledger beside the entry.';
  if ([...trimmed].length > REASON_MAX) return `Keep the reason to ${REASON_MAX.toLocaleString('en-AU')} characters or fewer.`;
  if (CONTROL.test(trimmed)) return 'Remove tabs and other special characters from the reason.';
  return null;
}

/**
 * One request ID per submitted contents. A retry of the same contents reuses
 * it, so the server returns the first result instead of posting twice. Only
 * different contents start a new one.
 */
export function useRequestId() {
  const current = useRef({ contents: '', id: '' });
  return useCallback((contents: unknown) => {
    const key = JSON.stringify(contents);
    if (current.current.contents !== key) current.current = { contents: key, id: crypto.randomUUID() };
    return current.current.id;
  }, []);
}
