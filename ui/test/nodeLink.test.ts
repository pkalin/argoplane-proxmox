import assert from 'node:assert/strict';
import { test } from 'node:test';
import { CLUSTER, MACHINE, clusterOf, isPrevious, linkable, nodeUrl, scopeKey } from '../src/nodeLink.ts';

const group = 'infrastructure.cluster.x-k8s.io';

test('only ProxmoxMachines of the namespace that are in the tree get a link', () => {
  const got = linkable({
    nodes: [
      { group, kind: 'ProxmoxMachine', namespace: 'a', name: 'm1' },
      { group, kind: 'ProxmoxMachine', namespace: 'b', name: 'other-namespace' },
      { group: 'cluster.x-k8s.io', kind: 'Machine', namespace: 'a', name: 'other-kind' },
    ],
    orphanedNodes: [{ group, kind: 'ProxmoxMachine', namespace: 'a', name: 'm2' }],
  }, MACHINE, 'a');
  assert.deepEqual([...got], ['m1', 'm2']);
  assert.equal(linkable(undefined, MACHINE, 'a').size, 0);
});

test('the link selects the machine and keeps path, tab and view', () => {
  const url = nodeUrl(
    { pathname: '/argo/applications/argocd/clusters', search: '?view=tree&node=cluster.x-k8s.io%2FCluster%2Fa%2Fc%2F0&tab=extension-0' },
    MACHINE, 'a', 'm1',
  );
  const [path, search] = url.split('?');
  const q = new URLSearchParams(search);
  assert.equal(path, '/argo/applications/argocd/clusters');
  assert.equal(q.get('node'), `${group}/ProxmoxMachine/a/m1/0`);
  assert.equal(q.get('tab'), 'extension-0');
  assert.equal(q.get('view'), 'tree');
});

test('a machine links back to its cluster only if Argo CD can open it', () => {
  const machine = { kind: 'ProxmoxMachine', metadata: { namespace: 'a', labels: { 'cluster.x-k8s.io/cluster-name': 'c' } } };
  const cluster = { group: 'cluster.x-k8s.io', kind: 'Cluster', namespace: 'a', name: 'c' };
  assert.equal(clusterOf(machine, { nodes: [cluster] }), 'c');
  assert.equal(clusterOf(machine, { nodes: [{ ...cluster, namespace: 'b' }] }), undefined);
  assert.equal(clusterOf({ kind: 'ProxmoxMachine', metadata: { namespace: 'a' } }, { nodes: [cluster] }), undefined);
  assert.equal(clusterOf(undefined, undefined), undefined);
});

test('a resource of another kind is the previous one', () => {
  assert.equal(isPrevious({ kind: 'Cluster' }, MACHINE), true);
  assert.equal(isPrevious({ kind: 'ProxmoxMachine' }, CLUSTER), true);
  assert.equal(isPrevious({ kind: 'Cluster' }, CLUSTER), false);
  assert.equal(isPrevious(undefined, CLUSTER), false);
});

test('a panel is new for every resource and Application', () => {
  const at = (kind: string, name: string, app: string) => scopeKey({
    resource: { kind, metadata: { namespace: 'a', name } }, application: { metadata: { namespace: 'argocd', name: app } },
  });
  assert.equal(at('Cluster', 'c', 'x'), at('Cluster', 'c', 'x'));
  assert.equal(new Set([at('Cluster', 'c', 'x'), at('Cluster', 'd', 'x'), at('Cluster', 'c', 'y'), at('ProxmoxMachine', 'c', 'x')]).size, 4);
  const uid = (u: string) => scopeKey({ resource: { kind: 'Cluster', metadata: { namespace: 'a', name: 'c', uid: u } } });
  assert.notEqual(uid('1'), uid('2'));
  assert.equal(scopeKey({}), scopeKey({ resource: undefined }));
});
