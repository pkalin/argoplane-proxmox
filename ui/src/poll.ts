type Page = Pick<Document, 'hidden' | 'addEventListener' | 'removeEventListener'>;

// Calls load now, then every ms while the page is visible, and when it becomes
// visible again. Only one call runs at a time: a slow one is waited for, so it
// is neither cancelled by the next nor able to overwrite a newer answer.
// Returns a function that stops and cancels.
export function poll(load: (signal: AbortSignal) => Promise<void>, ms: number, page: Page = document): () => void {
  const controller = new AbortController();
  let busy = false;
  const run = () => {
    if (busy) return;
    busy = true;
    load(controller.signal).finally(() => { busy = false; });
  };
  const tick = () => { if (!page.hidden) run(); };
  run();
  const id = setInterval(tick, ms);
  page.addEventListener('visibilitychange', tick);
  return () => {
    clearInterval(id);
    page.removeEventListener('visibilitychange', tick);
    controller.abort();
  };
}
