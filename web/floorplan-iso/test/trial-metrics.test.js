import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { SKINS } from '../js/skins.js';
import {
  ACTIONS, metricKeys, summarise, parseBudget, checkBudgets, compare, markdownTable,
} from '../tools/trial-metrics.mjs';

const skinIds = SKINS.map((s) => s.id);

test('frame intervals are summarised by median, 95th percentile and longest', () => {
  assert.deepEqual(summarise([16, 16, 16, 16, 100]), { frames: 5, fps: 62.5, p95FrameMs: 16, maxFrameMs: 100 });
  // Order must not matter: the page reports intervals as they happened.
  assert.deepEqual(summarise([100, 16, 16, 16, 16]), summarise([16, 16, 16, 16, 100]));
  assert.deepEqual(summarise([]), { frames: 0, fps: null, p95FrameMs: null, maxFrameMs: null });
});

test('a budget names a metric pattern, a comparison and a limit', () => {
  assert.deepEqual(parseBudget('zoom.*.fps>=50'), { pattern: 'zoom.*.fps', op: '>=', value: 50 });
  assert.deepEqual(parseBudget('*.*.maxFrameMs<=100'), { pattern: '*.*.maxFrameMs', op: '<=', value: 100 });
  for (const text of ['zoom.fps>=50', 'zoom.model.fps>50', 'zoom.model.fps>=fast']) {
    assert.throws(() => parseBudget(text), (err) => err instanceof Error && err.message.includes(text), text);
  }
});

test('a missed budget is reported for every metric it matches', () => {
  const metrics = { 'zoom.model.fps': 55, 'zoom.sketch.fps': 6.5, 'pan.model.renderMs': null };
  assert.deepEqual(checkBudgets(metrics, [parseBudget('zoom.*.fps>=50')]), [
    { budget: 'zoom.*.fps>=50', metric: 'zoom.model.fps', value: 55, ok: true },
    { budget: 'zoom.*.fps>=50', metric: 'zoom.sketch.fps', value: 6.5, ok: false },
  ]);
  assert.throws(() => checkBudgets(metrics, [parseBudget('pan.*.renderMs<=5')]), /pan\.\*\.renderMs<=5/);
  assert.throws(() => checkBudgets(metrics, [parseBudget('spin.*.fps>=50')]), /spin\.\*\.fps>=50/);
});

test('metrics are compared with a baseline', () => {
  const rows = compare({ 'zoom.model.fps': 55, 'pan.model.fps': 60, 'pan.model.renderMs': null }, { 'zoom.model.fps': 16, 'pan.model.renderMs': null });
  assert.deepEqual(rows, [
    { metric: 'zoom.model.fps', before: 16, after: 55, change: 39 },
    { metric: 'pan.model.fps', before: null, after: 60, change: null },
    { metric: 'pan.model.renderMs', before: null, after: null, change: null },
  ]);
  const table = markdownTable(rows, [{ budget: 'zoom.*.fps>=50', metric: 'zoom.model.fps', value: 55, ok: true }]).split('\n');
  assert.equal(table[0], '| Metric | Before | After | Change | Budget |');
  assert.equal(table[2], '| zoom.model.fps | 16.0 | 55.0 | +39.0 | met |');
  assert.equal(table[3], '| pan.model.fps |  | 60.0 |  |  |');
  assert.match(markdownTable(rows, [{ metric: 'pan.model.fps', ok: true }, { metric: 'pan.model.fps', ok: false }]), /pan\.model\.fps .* missed \|/);
});

test('the trial reports every action on every skin it should', () => {
  const keys = metricKeys(skinIds);
  const expected = ACTIONS.reduce((n, action) => n + (action.everySkin ? SKINS.length : 1) * action.measures.length, 0);
  assert.equal(keys.length, expected);
  assert.equal(new Set(keys).size, keys.length);
  for (const key of ['pan.neon.fps', 'rotate.model.maxFrameMs', 'selectAll.model.nextFrameMs', 'load.model.firstPictureMs']) {
    assert.ok(keys.includes(key), key);
  }
  assert.ok(!keys.includes('rotate.neon.fps'));
});

test('the recorded baseline holds every metric', async () => {
  const baseline = JSON.parse(await readFile(new URL('../tools/baselines/large-floor.json', import.meta.url), 'utf8'));
  assert.deepEqual(Object.keys(baseline.metrics), metricKeys(skinIds));
  assert.equal(baseline.plan, 'large-floor');
  assert.equal(baseline.renderer, 'svg');
  assert.equal(baseline.deviceScaleFactor, 2);
  assert.equal(baseline.schema, 1);
});
