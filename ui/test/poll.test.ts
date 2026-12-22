import { test } from 'node:test';
import assert from 'node:assert/strict';
import { poll } from '../src/poll.ts';

const settle = () => new Promise((r) => setImmediate(r));

function setup(t: any) {
  t.mock.timers.enable({ apis: ['setInterval'] });
  const calls: { signal: AbortSignal; done: () => void }[] = [];
  const page = Object.assign(new EventTarget(), { hidden: false });
  const stop = poll((signal) => new Promise<void>((done) => { calls.push({ signal, done }); }), 30, page as any);
  return { calls, page, stop, tick: (ms: number) => t.mock.timers.tick(ms) };
}

test('a call slower than the interval is waited for', async (t) => {
  const { calls, page, stop, tick } = setup(t);
  tick(90);
  page.dispatchEvent(new Event('visibilitychange'));
  assert.equal(calls.length, 1);
  assert.equal(calls[0].signal.aborted, false);
  calls[0].done();
  await settle();
  tick(30);
  assert.equal(calls.length, 2);
  stop();
});

test('a hidden page rests and catches up when shown', async (t) => {
  const { calls, page, stop, tick } = setup(t);
  calls[0].done();
  await settle();
  page.hidden = true;
  tick(90);
  assert.equal(calls.length, 1);
  page.hidden = false;
  page.dispatchEvent(new Event('visibilitychange'));
  assert.equal(calls.length, 2);
  stop();
});

test('stopping cancels the running call and the timer', (t) => {
  const { calls, page, stop, tick } = setup(t);
  stop();
  assert.equal(calls[0].signal.aborted, true);
  tick(90);
  page.dispatchEvent(new Event('visibilitychange'));
  assert.equal(calls.length, 1);
});
