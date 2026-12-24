import { StrictMode } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { isNotFound, useLoad } from './useLoad';

describe('useLoad', () => {
  it('reads once and reports the loaded data', async () => {
    const read = vi.fn().mockResolvedValue([]);
    const { result, rerender } = renderHook(() => useLoad(read));
    expect(result.current.isLoading).toBe(true);
    await waitFor(() => expect(result.current.data).toEqual([]));
    rerender();
    expect(result.current.isLoading).toBe(false);
    expect(result.current.error).toBeNull();
    expect(read).toHaveBeenCalledTimes(1);
  });

  it('reads once on failure and reads again only on reload', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const read = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValue('ok');
    const { result, rerender } = renderHook(() => useLoad(read));
    await waitFor(() => expect(result.current.error).toBeInstanceOf(Error));
    rerender();
    expect(result.current.data).toBeUndefined();
    expect(read).toHaveBeenCalledTimes(1);
    await act(() => result.current.reload());
    expect(result.current).toMatchObject({ data: 'ok', error: null, isLoading: false });
    expect(read).toHaveBeenCalledTimes(2);
  });

  it('keeps loaded data when a later read fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const read = vi.fn().mockResolvedValueOnce('first').mockRejectedValue(new Error('offline'));
    const { result } = renderHook(() => useLoad(read));
    await waitFor(() => expect(result.current.data).toBe('first'));
    await act(() => result.current.reload());
    expect(result.current.data).toBe('first');
    expect(result.current.error).toBeInstanceOf(Error);
  });

  it('ignores a slow earlier read that finishes after a newer one', async () => {
    let finishSlow: (value: string) => void = () => {};
    const read = vi.fn()
      .mockReturnValueOnce(new Promise<string>((resolve) => { finishSlow = resolve; }))
      .mockResolvedValue('new');
    const { result } = renderHook(() => useLoad(read));
    await act(() => result.current.reload());
    expect(result.current.data).toBe('new');
    await act(async () => { finishSlow('old'); });
    expect(result.current).toMatchObject({ data: 'new', isLoading: false });
  });

  it('reads once under StrictMode, for an empty reply and for a failure', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const empty = vi.fn().mockResolvedValue([]);
    const first = renderHook(() => useLoad(empty), { wrapper: StrictMode });
    await waitFor(() => expect(first.result.current.data).toEqual([]));
    expect(empty).toHaveBeenCalledTimes(1);

    const failing = vi.fn().mockRejectedValue(new Error('offline'));
    const second = renderHook(() => useLoad(failing), { wrapper: StrictMode });
    await waitFor(() => expect(second.result.current.error).toBeInstanceOf(Error));
    expect(failing).toHaveBeenCalledTimes(1);
  });

  it('waits until enabled and does not read again when enabled a second time', async () => {
    const read = vi.fn().mockResolvedValue('history');
    const { result, rerender } = renderHook(({ enabled }) => useLoad(read, { enabled }), { initialProps: { enabled: false } });
    expect(read).not.toHaveBeenCalled();
    expect(result.current.isLoading).toBe(false);
    rerender({ enabled: true });
    await waitFor(() => expect(result.current.data).toBe('history'));
    rerender({ enabled: false });
    rerender({ enabled: true });
    expect(read).toHaveBeenCalledTimes(1);
  });

  it('drops the old data and reads again when the key changes', async () => {
    const read = vi.fn((id: string) => Promise.resolve(id));
    const { result, rerender } = renderHook(({ id }) => useLoad(() => read(id), { key: id }), { initialProps: { id: 'a' } });
    await waitFor(() => expect(result.current.data).toBe('a'));
    rerender({ id: 'b' });
    await waitFor(() => expect(result.current.data).toBe('b'));
    expect(read).toHaveBeenCalledTimes(2);
  });
});

describe('isNotFound', () => {
  it('is true only for an HTTP 404 reply', () => {
    expect(isNotFound({ isAxiosError: true, response: { status: 404 } })).toBe(true);
    expect(isNotFound({ isAxiosError: true, response: { status: 500 } })).toBe(false);
    expect(isNotFound({ isAxiosError: true })).toBe(false);
    expect(isNotFound(new Error('not found'))).toBe(false);
  });
});
