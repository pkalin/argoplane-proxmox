import assert from 'node:assert/strict';
import { test } from 'node:test';
import { linkableMachines, machineUrl } from '../src/nodeLink.ts';

const group = 'infrastructure.cluster.x-k8s.io';

test('only ProxmoxMachines of the namespace that are in the tree get a link', () => {
  const got = linkableMachines({
    nodes: [
      { group, kind: 'ProxmoxMachine', namespace: 'a', name: 'm1' },
      { group, kind: 'ProxmoxMachine', namespace: 'b', name: 'other-namespace' },
      { group: 'cluster.x-k8s.io', kind: 'Machine', namespace: 'a', name: 'other-kind' },
    ],
    orphanedNodes: [{ group, kind: 'ProxmoxMachine', namespace: 'a', name: 'm2' }],
  }, 'a');
  assert.deepEqual([...got], ['m1', 'm2']);
  assert.equal(linkableMachines(undefined, 'a').size, 0);
});

test('the link selects the machine and keeps path, tab and view', () => {
  const url = machineUrl(
    { pathname: '/argo/applications/argocd/clusters', search: '?view=tree&node=cluster.x-k8s.io%2FCluster%2Fa%2Fc%2F0&tab=extension-0' },
    'a', 'm1',
  );
  const [path, search] = url.split('?');
  const q = new URLSearchParams(search);
  assert.equal(path, '/argo/applications/argocd/clusters');
  assert.equal(q.get('node'), `${group}/ProxmoxMachine/a/m1/0`);
  assert.equal(q.get('tab'), 'extension-0');
  assert.equal(q.get('view'), 'tree');
});
