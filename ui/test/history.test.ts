import assert from 'node:assert/strict';
import { test } from 'node:test';
import { linePath, machineLines, nearest, stats, ticks, top } from '../src/history.ts';

test('ticks end at or above the largest value', () => {
  assert.deepEqual(ticks(0.1, false), [0, 0.05, 0.1]);
  assert.deepEqual(ticks(0.37, false), [0, 0.1, 0.2, 0.3, 0.4]);
  assert.deepEqual(ticks(1, false), [0, 0.5, 1]);
});

test('byte ticks are powers of two', () => {
  const gib = 2 ** 30;
  assert.deepEqual(ticks(8 * gib, true), [0, 2 * gib, 4 * gib, 6 * gib, 8 * gib]);
  assert.deepEqual(ticks(6 * gib, true), [0, 2 * gib, 4 * gib, 6 * gib]);
  assert.deepEqual(ticks(1024, true), [0, 256, 512, 768, 1024]);
});

test('the axis never ends below its floor', () => {
  assert.equal(top([[1, null], [3, 2]], 2), 3);
  assert.equal(top([[null], []], 2), 2);
});

test('stats skip gaps', () => {
  assert.deepEqual(stats([1, null, 3]), { avg: 2, max: 3 });
  assert.deepEqual(stats([0, 0]), { avg: 0, max: 0 });
  assert.equal(stats([null, null]), null);
});

test('a line breaks at a gap and a lone value is a dot', () => {
  const id = (n: number) => n;
  assert.equal(linePath([1, 2, null, 4], id, id), 'M0.0,1.0L1.0,2.0M3.0,4.0h0');
  assert.equal(linePath([null, null], id, id), '');
});

test('the closest point is found, also outside the range', () => {
  assert.deepEqual([-5, 29, 31, 100, 999].map((t) => nearest([0, 60, 120], t)), [0, 0, 1, 2, 2]);
});

test('only the busiest machines get a line, the others share one', () => {
  const machine = (name: string, v: number | null) => ({ name, cpu: [v, v], mem: [v, null], cpuAvg: v, memAvg: v });
  const six = ['a', 'b', 'c', 'd', 'e', 'f'].map((n, i) => machine(n, i));
  assert.deepEqual(machineLines(six, 'cpu').map((l) => l.name), ['a', 'b', 'c', 'd', 'e', 'f']);
  const lines = machineLines([...six, machine('g', 9), machine('off', null)], 'mem');
  assert.deepEqual(lines.map((l) => l.name), ['g', 'f', 'e', 'd', 'c', undefined]);
  assert.deepEqual(lines[5], { others: 2, avg: 0.5, values: [0.5, null] });
  // The backend's average decides, not the points: here one point is a single sample.
  const short = { name: 'short', cpu: [0.1, 1], mem: [], cpuAvg: 0.17, memAvg: null };
  const ranked = machineLines([short, ...['b', 'c', 'd', 'e', 'f', 'g'].map((n) => machine(n, 0.3))], 'cpu');
  assert.ok(!ranked.some((l) => l.name === 'short'));
  assert.deepEqual(machineLines([], 'cpu'), []);
});
