import { useState, useCallback } from 'react';

export function useApiMutation<T, P extends unknown[]>() {
  const [isLoading, setIsLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const mutate = useCallback(async (apiCall: (...params: P) => Promise<T>, ...params: P) => {
    setIsLoading(true);
    setError(null);
    try {
      const result = await apiCall(...params);
      setIsLoading(false);
      return result;
    } catch (err) {
      const errorMessage = err instanceof Error ? err.message : 'An error occurred';
      setError(errorMessage);
      setIsLoading(false);
      throw err;
    }
  }, []);

  return { mutate, isLoading, error };
}
