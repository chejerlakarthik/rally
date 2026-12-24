import { describe, it, expect } from 'vitest';
import { renderHook, act } from '@testing-library/react';
import { useApiMutation } from './useApi';

describe('useApiMutation Hook', () => {
  it('handles successful mutation', async () => {
    const { result } = renderHook(() => useApiMutation<number, [number, number]>());

    await act(async () => {
      const sum = await result.current.mutate(async (a, b) => a + b, 2, 3);
      expect(sum).toBe(5);
    });

    expect(result.current.isLoading).toBe(false);
    expect(result.current.error).toBeNull();
  });

  it('handles mutation errors', async () => {
    const { result } = renderHook(() => useApiMutation<void, []>());

    await act(async () => {
      try {
        await result.current.mutate(async () => {
          throw new Error('Mutation failed');
        });
      } catch {
        // Expected
      }
    });

    expect(result.current.isLoading).toBe(false);
    expect(result.current.error).toBe('Mutation failed');
  });
});
