import { StrictMode } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { usePagedLoad } from './usePagedLoad';

interface Row { id: string }
const rows = (from: number, count: number): Row[] => Array.from({ length: count }, (_, i) => ({ id: `row-${from + i}` }));
const idOf = (row: Row) => row.id;

/** A server with `size` rows that returns pages of `pageSize`. */
function server(size: number, pageSize: number) {
  return vi.fn(async (offset: number) => ({ items: rows(offset, Math.max(0, Math.min(pageSize, size - offset))), total: size }));
}

describe('usePagedLoad', () => {
  it('reads the first page once and reports the total', async () => {
    const read = server(5, 2);
    const { result, rerender } = renderHook(() => usePagedLoad(read, idOf), { wrapper: StrictMode });
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    rerender();
    expect(result.current).toMatchObject({ total: 5, hasMore: true, isLoading: false, isLoadingMore: false, moreError: null });
    expect(read).toHaveBeenCalledTimes(1);
    expect(read).toHaveBeenCalledWith(0);
  });

  it('appends each next page and stops when all rows are loaded', async () => {
    const read = server(5, 2);
    const { result } = renderHook(() => usePagedLoad(read, idOf));
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    await act(() => result.current.loadMore());
    expect(read).toHaveBeenLastCalledWith(2);
    expect(result.current.items).toHaveLength(4);
    expect(result.current.hasMore).toBe(true);
    await act(() => result.current.loadMore());
    expect(read).toHaveBeenLastCalledWith(4);
    expect(result.current.items?.map(idOf)).toEqual(['row-0', 'row-1', 'row-2', 'row-3', 'row-4']);
    expect(result.current.hasMore).toBe(false);
    await act(() => result.current.loadMore());
    expect(read).toHaveBeenCalledTimes(3);
  });

  it('keeps the loaded pages when the next page fails, and reads again only on request', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const read = server(4, 2);
    const { result, rerender } = renderHook(() => usePagedLoad(read, idOf));
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    read.mockRejectedValueOnce(new Error('offline'));
    await act(() => result.current.loadMore());
    rerender();
    expect(result.current.moreError).toBeInstanceOf(Error);
    expect(result.current.error).toBeNull();
    expect(result.current.items).toHaveLength(2);
    expect(result.current.hasMore).toBe(true);
    expect(read).toHaveBeenCalledTimes(2);
    await act(() => result.current.loadMore());
    expect(read).toHaveBeenLastCalledWith(2);
    expect(result.current).toMatchObject({ moreError: null, hasMore: false });
    expect(result.current.items).toHaveLength(4);
  });

  it('does not start a second read of the same page while one is in flight', async () => {
    const read = server(4, 2);
    const { result } = renderHook(() => usePagedLoad(read, idOf));
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    await act(async () => {
      await Promise.all([result.current.loadMore(), result.current.loadMore()]);
    });
    expect(read).toHaveBeenCalledTimes(2);
    expect(result.current.items).toHaveLength(4);
  });

  it('reads the following page when called again before the next render', async () => {
    const read = server(7, 2);
    const { result } = renderHook(() => usePagedLoad(read, idOf));
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    const beforeRender = result.current.loadMore;
    await act(async () => {
      await beforeRender();
      await beforeRender();
    });
    expect(read.mock.calls.map(([offset]) => offset)).toEqual([0, 2, 4]);
    expect(result.current.items).toHaveLength(6);
    expect(result.current.hasMore).toBe(true);
  });

  it('shows a row once when a later page repeats it', async () => {
    // A session that finishes between two reads moves every older row down one place.
    const read = vi.fn()
      .mockResolvedValueOnce({ items: rows(0, 2), total: 4 })
      .mockResolvedValueOnce({ items: rows(1, 2), total: 4 })
      .mockResolvedValueOnce({ items: rows(3, 1), total: 4 });
    const { result } = renderHook(() => usePagedLoad(read, idOf));
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    await act(() => result.current.loadMore());
    expect(result.current.items?.map(idOf)).toEqual(['row-0', 'row-1', 'row-2']);
    expect(result.current.hasMore).toBe(false);
  });

  it('stops when a page is empty although the total says more', async () => {
    const read = vi.fn()
      .mockResolvedValueOnce({ items: rows(0, 2), total: 5 })
      .mockResolvedValue({ items: [], total: 5 });
    const { result } = renderHook(() => usePagedLoad(read, idOf));
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    await act(() => result.current.loadMore());
    expect(result.current.hasMore).toBe(false);
    await act(() => result.current.loadMore());
    expect(read).toHaveBeenCalledTimes(2);
  });

  it('starts again from the first page when the key changes, and drops a late page of the old key', async () => {
    let releaseOld: (page: { items: Row[]; total: number }) => void = () => {};
    const read = vi.fn()
      .mockResolvedValueOnce({ items: rows(0, 2), total: 4 })
      .mockImplementationOnce(() => new Promise((resolve) => { releaseOld = resolve; }))
      .mockResolvedValueOnce({ items: rows(100, 1), total: 1 });
    const { result, rerender } = renderHook(({ key }) => usePagedLoad(read, idOf, { key }), { initialProps: { key: 'a' } });
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    void act(() => { void result.current.loadMore(); });
    rerender({ key: 'b' });
    await waitFor(() => expect(result.current.items?.map(idOf)).toEqual(['row-100']));
    expect(read).toHaveBeenLastCalledWith(0);
    await act(async () => { releaseOld({ items: rows(2, 2), total: 4 }); });
    expect(result.current.items?.map(idOf)).toEqual(['row-100']);
    expect(result.current).toMatchObject({ total: 1, hasMore: false, isLoadingMore: false });
    expect(read).toHaveBeenCalledTimes(3);
  });

  it('holds the first read until it is enabled', async () => {
    const read = server(1, 2);
    const { result, rerender } = renderHook(({ enabled }) => usePagedLoad(read, idOf, { enabled }), { initialProps: { enabled: false } });
    expect(read).not.toHaveBeenCalled();
    rerender({ enabled: true });
    await waitFor(() => expect(result.current.items).toHaveLength(1));
    expect(read).toHaveBeenCalledTimes(1);
  });
});
