import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useLoad } from './useLoad';

interface Page<T> {
  items: T[];
  total: number;
}

interface PagedLoadOptions {
  /** Hold the first read until this is true, such as when a tab is opened. */
  enabled?: boolean;
  /** Identity of the list, such as its filters. A new key starts again from the first page. */
  key?: unknown;
}

/** The pages after the first, and the key of the list they belong to. */
interface LaterPages<T> {
  key: unknown;
  items: T[];
  /** Rows the server returned, which is the offset of the next page. */
  fetched: number;
  total: number | null;
  /** The server returned an empty page, so there is nothing more to read. */
  ended: boolean;
  error: unknown;
  isLoading: boolean;
}

const noLaterPages = <T,>(key: unknown): LaterPages<T> => ({
  key, items: [], fetched: 0, total: null, ended: false, error: null, isLoading: false,
});

/**
 * Reads a list one page at a time. The first page has the guarantees of
 * `useLoad`: it is read once, and an empty or failed reply does not start
 * another read. Each later page is read only when `loadMore` is called.
 *
 * A failed later page sets `moreError` and keeps every page already loaded.
 * A row that a later page repeats, because the list grew between two reads,
 * is shown once.
 */
export function usePagedLoad<T>(
  readPage: (offset: number) => Promise<Page<T>>,
  idOf: (item: T) => string,
  { enabled = true, key }: PagedLoadOptions = {},
) {
  const first = useLoad(() => readPage(0), { enabled, key });
  const [stored, setStored] = useState<LaterPages<T>>(() => noLaterPages(key));
  // Pages of another key belong to a list that is no longer shown.
  const later = stored.key === key ? stored : noLaterPages<T>(key);

  const latestRead = useRef(readPage);
  const latestKey = useRef(key);
  const readingKey = useRef<unknown>(NOT_READING);
  // Rows read by later pages, counted the moment a reply arrives. `offset`
  // below only moves on the next render, and a call made before that render
  // must not read the same page again.
  const laterRows = useRef<{ key: unknown; count: number }>({ key, count: 0 });
  useEffect(() => {
    latestRead.current = readPage;
    latestKey.current = key;
  });

  const firstPage = first.data;
  const total = later.total ?? firstPage?.total ?? 0;
  const firstPageSize = firstPage?.items.length ?? 0;
  const offset = firstPageSize + later.fetched;
  const hasMore = firstPage !== undefined && !later.ended && offset < total;

  const items = useMemo(() => {
    if (!firstPage) return undefined;
    const seen = new Set<string>();
    return [...firstPage.items, ...later.items].filter((item) => {
      const id = idOf(item);
      if (seen.has(id)) return false;
      seen.add(id);
      return true;
    });
    // idOf reads a fixed field. Callers do not have to memoise it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [firstPage, later.items]);

  const loadMore = useCallback(async () => {
    if (!hasMore || readingKey.current === key) return;
    readingKey.current = key;
    const forThisList = (previous: LaterPages<T>) => (previous.key === key ? previous : noLaterPages<T>(key));
    setStored((previous) => ({ ...forThisList(previous), error: null, isLoading: true }));
    try {
      if (laterRows.current.key !== key) laterRows.current = { key, count: 0 };
      const page = await latestRead.current(firstPageSize + laterRows.current.count);
      if (latestKey.current !== key) return;
      laterRows.current.count += page.items.length;
      setStored((previous) => {
        const base = forThisList(previous);
        return {
          ...base,
          items: [...base.items, ...page.items],
          fetched: base.fetched + page.items.length,
          total: page.total,
          ended: page.items.length === 0,
          error: null,
          isLoading: false,
        };
      });
    } catch (error) {
      console.error('Failed to load the next page:', error);
      if (latestKey.current !== key) return;
      setStored((previous) => ({ ...forThisList(previous), error, isLoading: false }));
    } finally {
      if (readingKey.current === key) readingKey.current = NOT_READING;
    }
  }, [hasMore, key, firstPageSize]);

  const reloadFirst = first.reload;
  const reload = useCallback(async () => {
    setStored(noLaterPages(latestKey.current));
    laterRows.current = { key: latestKey.current, count: 0 };
    await reloadFirst();
  }, [reloadFirst]);

  return {
    items,
    total,
    error: first.error,
    isLoading: first.isLoading,
    isLoadingMore: later.isLoading,
    moreError: later.error,
    hasMore,
    reload,
    loadMore,
  };
}

const NOT_READING = Symbol('not reading');
