import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createAdminClient } from '../js/admin/client.js';
import { changeDashboardColumns, dashboardColumns, moveDashboardCard } from '../js/admin/dashboard.js';

import { checkCollectionName, dashboardCollection, metricBars, readDashboardCollections } from '../js/admin/dashboard-collections.js';

const placement = (cardId, column, visible = true) => ({ cardId, column, visible });

test('the dashboard keeps the saved order and visibility for cards present in the current scope', () => {
  const snapshot = { cards: ['needsAttention', 'peopleAccess', 'workplaceCoverage', 'auditActivity'].map((id) => ({ id })) };
  const layout = { columns: 2, cards: [
    placement('floorPlanStatus', 1),
    placement('peopleAccess', 1),
    placement('workplaceCoverage', 1, false),
    placement('needsAttention', 1),
  ] };
  assert.deepEqual(
    dashboardColumns(snapshot, layout).map((column) => column.map(({ id }) => id)),
    [['peopleAccess', 'needsAttention'], ['auditActivity']],
  );
});

test('layout changes and moves preserve visibility and never duplicate a card', () => {
  const cards = [placement('needsAttention', 1), placement('workplaceCoverage', 1, false), placement('auditActivity', 2)];
  const moved = moveDashboardCard(cards, 'auditActivity', 1, 'workplaceCoverage');
  assert.deepEqual(moved, [placement('needsAttention', 1), placement('auditActivity', 1), placement('workplaceCoverage', 1, false)]);
  const single = changeDashboardColumns({ columns: 2, cards }, 1);
  assert.deepEqual(single, { columns: 1, cards: cards.map((card) => ({ ...card, column: 1 })) });
  assert.deepEqual(changeDashboardColumns(single, 2), { columns: 2, cards });
  assert.equal(moveDashboardCard(cards, 'auditActivity', 2, 'auditActivity'), cards);
});

test('dashboard API calls preserve query scope and use the signed-in write guard with version zero', async () => {
  const sent = [];
  const client = createAdminClient(async (url, init) => {
    sent.push([url, init.method, init.headers['X-Spaceweave'], init.body, init.credentials]);
    return Response.json({});
  });
  const layout = { columns: 1, cards: [placement('needsAttention', 1)] };
  await client.dashboard();
  await client.dashboard('London Office');
  await client.dashboardItems('needsAttention', { bucket: 'reviewPlans', siteId: 'London Office', cursor: 'a+b=' });
  await client.dashboardView();
  await client.saveDashboardView(0, layout);
  await client.resetDashboardView(1);
  assert.deepEqual(sent, [
    ['/operator/v1/dashboard', 'GET', undefined, undefined, 'same-origin'],
    ['/operator/v1/dashboard?siteId=London+Office', 'GET', undefined, undefined, 'same-origin'],
    ['/operator/v1/dashboard/cards/needsAttention/items?bucket=reviewPlans&siteId=London+Office&cursor=a%2Bb%3D', 'GET', undefined, undefined, 'same-origin'],
    ['/operator/v1/dashboard/view', 'GET', undefined, undefined, 'same-origin'],
    ['/operator/v1/dashboard/view?basedOn=0', 'PUT', '1', JSON.stringify(layout), 'same-origin'],
    ['/operator/v1/dashboard/view?basedOn=1', 'DELETE', '1', undefined, 'same-origin'],
  ]);
});


test('invalid or unavailable collection links fall back to Overview', () => {
  const privateCollection = { id: 'custom-my-layout', name: 'Office' };
  assert.equal(dashboardCollection('dora', [privateCollection]).name, 'DORA');
  assert.equal(dashboardCollection('custom-my-layout', [privateCollection]), privateCollection);
  assert.equal(dashboardCollection('custom-my-layout', []).id, 'overview');
  assert.equal(dashboardCollection('', []).id, 'overview');
});

test('custom collections preserve valid layouts and reject conflicting names', () => {
  const layout = { id: 'custom-my-layout', name: '  Office  ', columns: 1, cards: [
    placement('floorPlanStatus', 1), placement('floorPlanStatus', 1, false),
    placement('peopleAccess', 2), placement('unknown', 1),
  ] };
  const collections = readDashboardCollections(JSON.stringify([
    layout, { ...layout, name: 'Duplicate id' },
    { ...layout, id: 'metrics' }, null,
  ]), ['floorPlanStatus', 'peopleAccess']);
  assert.deepEqual(collections, [{ ...layout, name: 'Office', cards: [placement('floorPlanStatus', 1)] }]);
  assert.match(checkCollectionName(' OFFICE ', collections), /already exists/);
  assert.match(checkCollectionName(' metrics ', collections), /already exists/);
  assert.match(checkCollectionName('  ', collections), /Enter/);
  assert.equal(checkCollectionName('office', collections, layout.id), '');
  assert.deepEqual(readDashboardCollections('invalid JSON', []), []);
});

test('metric comparisons preserve zero counts and scale against each series maximum', () => {
  const buckets = [{ id: 'approved', count: 4 }, { id: 'working', count: 0 }, { id: 'failed', count: 1 }];
  assert.deepEqual(metricBars(buckets).map(({ fill }) => fill), [100, 0, 25]);
  assert.deepEqual(metricBars([{ id: 'failed', count: 0 }]), [{ id: 'failed', count: 0, fill: 0 }]);
  assert.deepEqual(metricBars([]), []);
});
