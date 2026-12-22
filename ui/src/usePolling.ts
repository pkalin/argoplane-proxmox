import * as React from 'react';
import { poll } from './poll';

// `load` must be stable between renders and must not reject.
export function usePolling(load: (signal: AbortSignal) => Promise<void>, ms: number): void {
  React.useEffect(() => poll(load, ms), [load, ms]);
}
