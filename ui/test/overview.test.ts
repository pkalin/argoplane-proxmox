import assert from 'node:assert/strict';
import { test } from 'node:test';
import { byHost, diskTotal, guestText, shareOf, sourceName, memoryShare, movedFrom, placement, shortName, sortMachines, summarize } from '../src/overview.ts';
import type { MachineView } from '../src/types.ts';

const vm = (name: string, node: string, extra: Partial<MachineView> = {}): MachineView => ({
  namespace: 'a', name, node, expectedNode: node, state: 'running', qmpStatus: 'running', cpuUsage: 0,
  cpus: 2, memoryBytes: 8, memoryUsedBytes: 4, disks: [{ slot: 'scsi0', storage: 's', volume: 'v', sizeBytes: 10 }],
  ...extra,
});
const cp = (name: string, node: string, extra: Partial<MachineView> = {}) => vm(name, node, { controlPlane: true, ...extra });

test('problems come first, then the control plane, then names', () => {
  const got = sortMachines([
    vm('w2', 'h1'), vm('w1', 'h1'), cp('cp1', 'h1'), vm('w3', 'h1', { state: 'stopped', qmpStatus: 'stopped' }),
    { namespace: 'a', name: 'w4', cpuUsage: 0, error: 'no VM' },
  ]);
  assert.deepEqual(got.map((m) => m.name), ['w3', 'w4', 'cp1', 'w1', 'w2']);
});

test('the summary counts machines without a VM', () => {
  assert.deepEqual(summarize([vm('w1', 'h1'), vm('w2', 'h2'), { namespace: 'a', name: 'w3', cpuUsage: 0, error: 'no VM' }]), {
    total: 3, problems: 1, cpus: 4, memoryBytes: 16, memoryUsedBytes: 8, diskBytes: 20,
  });
});

test('a host is flagged only when losing it loses the control plane majority', () => {
  const flagged = (ms: MachineView[]) => placement(ms).filter((h) => h.breaksQuorum).map((h) => h.host);
  assert.deepEqual(flagged([cp('a', 'h1'), cp('b', 'h1'), cp('c', 'h2')]), ['h1']);
  assert.deepEqual(flagged([cp('a', 'h1'), cp('b', 'h2'), cp('c', 'h3')]), []);
  assert.deepEqual(flagged([cp('a', 'h1')]), []);
  assert.deepEqual(flagged([cp('a', 'h1'), cp('b', 'h1'), cp('c', 'h2'), cp('d', 'h3'), cp('e', 'h4')]), []);
  assert.deepEqual(flagged([vm('w1', 'h1'), vm('w2', 'h1')]), []);
});

test('placement counts roles per host', () => {
  assert.deepEqual(placement([vm('w1', 'h2'), cp('a', 'h1'), vm('w2', 'h2')]), [
    { host: 'h1', controlPlanes: 1, workers: 0, breaksQuorum: false },
    { host: 'h2', controlPlanes: 0, workers: 2, breaksQuorum: false },
  ]);
});

test('a machine counts as moved only when both hosts are known', () => {
  assert.equal(movedFrom(vm('w', 'h2', { expectedNode: 'h1' })), 'h1');
  assert.equal(movedFrom(vm('w', 'h1')), undefined);
  assert.equal(movedFrom(vm('w', 'h1', { expectedNode: undefined })), undefined);
});

test('the map keeps machines that could not be read', () => {
  const lost: MachineView = { namespace: 'a', name: 'w3', cpuUsage: 0, error: 'no VM' };
  const got = byHost([vm('w1', 'h2'), { ...lost, expectedNode: 'h1' }, lost, vm('w2', 'h2')]);
  assert.deepEqual(got.map((g) => [g.host, g.machines.length]), [['h1', 1], ['h2', 2], ['no host known', 1]]);
  assert.equal(memoryShare(lost), undefined);
  assert.equal(memoryShare(vm('w1', 'h1')), 0.5);
});

test('a machine name loses only its own cluster in front', () => {
  assert.equal(shortName('demo', 'demo-md-0-x'), 'md-0-x');
  assert.equal(shortName('demo', 'demonstration-x'), 'demonstration-x');
});

test('a guest value without a series is unknown, not zero', () => {
  const size = (n: number) => `${n} B`;
  assert.deepEqual(guestText({ memoryUsedBytes: 5, cpuRequested: 0.345 }, size), { used: '5 B', requestedMemory: 'unknown', requestedCpu: '0.34', requests: 'unknown, 0.34 CPU' });
  assert.deepEqual(guestText({}, size), { used: 'unknown', requestedMemory: 'unknown', requestedCpu: 'unknown', requests: 'unknown' });
  assert.equal(guestText({ memoryRequestedBytes: 7, cpuRequested: 2 }, size).requests, '7 B, 2 CPU');
  assert.equal(shareOf(undefined, 8), undefined);
  assert.equal(shareOf(2, 8), 0.25);
});

test('from Prometheus only the root disk counts, and the source is named', () => {
  const series: MachineView = { namespace: 'a', name: 'w', cpuUsage: 0, source: 'prometheus', rootDiskBytes: 40 };
  assert.equal(diskTotal(series), 40);
  assert.equal(summarize([series, { ...series, rootDiskBytes: undefined }]).diskBytes, 40);
  assert.equal(sourceName(series.source), 'Prometheus');
  assert.equal(sourceName(undefined), 'Proxmox');
});
