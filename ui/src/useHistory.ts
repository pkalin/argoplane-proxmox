import * as React from 'react';
import { useVisibleInterval } from '@argoplane/shared';
import { HistoryRange } from './types';

// Loads the history of the chosen range and keeps it fresh. `fetcher` must be
// stable between renders.
export function useHistory<T extends { range: HistoryRange }>(
  fetcher: (range: HistoryRange, signal?: AbortSignal) => Promise<T>, interval: number,
) {
  const [range, setRange] = React.useState<HistoryRange>('hour');
  const [data, setData] = React.useState<T | null>(null);
  const [error, setError] = React.useState<string | null>(null);

  const load = React.useCallback((signal?: AbortSignal) => {
    fetcher(range, signal)
      .then((v) => {
        if (signal?.aborted) return;
        setData(v);
        setError(null);
      })
      .catch((e) => { if (!signal?.aborted) setError(e.message); });
  }, [fetcher, range]);

  React.useEffect(() => {
    const c = new AbortController();
    setError(null);
    load(c.signal);
    return () => c.abort();
  }, [load]);

  useVisibleInterval(load, interval);

  // Values of the old range stay out of sight until the new ones are here.
  return { range, setRange, data: data?.range === range ? data : null, error };
}
