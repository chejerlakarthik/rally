import { useCallback, useEffect, useRef, useState } from 'react';
import { isAxiosError } from 'axios';

interface LoadState<T> {
  data: T | undefined;
  error: unknown;
  isLoading: boolean;
}

interface LoadOptions {
  /** Hold the first read until this is true, such as when a tab is opened. */
  enabled?: boolean;
  /** Identity of what is read. A new key drops the old data and reads again. */
  key?: unknown;
}

const NOT_STARTED = Symbol('not started');

/**
 * Reads once and keeps the outcome separate from the size of the result, so an
 * empty or failed reply cannot start another read. Only `reload` reads again.
 *
 * A failed reload keeps the data that is already on screen and sets `error`,
 * so a caller can tell the four states apart:
 * loading (`isLoading`, no data), failed (`error`, no data),
 * stale (`error` with data) and loaded.
 */
export function useLoad<T>(read: () => Promise<T>, { enabled = true, key }: LoadOptions = {}) {
  const [state, setState] = useState<LoadState<T>>({ data: undefined, error: null, isLoading: enabled });
  const latestRead = useRef(read);
  const startedKey = useRef<unknown>(NOT_STARTED);
  const run = useRef(0);

  useEffect(() => {
    latestRead.current = read;
  });

  const reload = useCallback(async () => {
    const current = ++run.current;
    setState((previous) => ({ ...previous, isLoading: true }));
    try {
      const data = await latestRead.current();
      if (current === run.current) setState({ data, error: null, isLoading: false });
    } catch (error) {
      console.error('Failed to load:', error);
      if (current === run.current) setState((previous) => ({ ...previous, error, isLoading: false }));
    }
  }, []);

  useEffect(() => {
    if (!enabled || startedKey.current === key) return;
    const isNewKey = startedKey.current !== NOT_STARTED;
    startedKey.current = key;
    if (isNewKey) setState({ data: undefined, error: null, isLoading: true });
    void reload();
  }, [enabled, key, reload]);

  return { ...state, reload };
}

/** True only when the server replied that the resource does not exist. */
export function isNotFound(error: unknown): boolean {
  return isAxiosError(error) && error.response?.status === 404;
}
