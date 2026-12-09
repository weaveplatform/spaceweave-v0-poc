import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createTimeline, summary } from '../js/debug/timeline.js';

test('a bucket keeps the worst frame, the sum of renders or the last heap reading', () => {
  const max = createTimeline({ fold: 'max', bucketMs: 100, buckets: 4 });
  const sum = createTimeline({ fold: 'sum', bucketMs: 100, buckets: 4 });
  const last = createTimeline({ fold: 'last', bucketMs: 100, buckets: 4 });
  for (const [t, v] of [[0, 5], [40, 9], [90, 2]]) { max.add(t, v); sum.add(t, v); last.add(t, v); }
  assert.deepEqual(max.series(), [null, null, null, 9]);
  assert.deepEqual(sum.series(), [null, null, null, 16]);
  assert.deepEqual(last.series(), [null, null, null, 2]);
});

test('the window scrolls, and buckets nothing landed in stay empty', () => {
  const line = createTimeline({ bucketMs: 100, buckets: 4 });
  line.add(0, 1);
  line.add(100, 2);
  line.add(350, 4); // skips the bucket at 200
  assert.deepEqual(line.series(), [1, 2, null, 4]);
  line.tick(520); // two quiet buckets push the first two out
  assert.deepEqual(line.series(), [null, 4, null, null]);
  line.tick(5000); // far beyond the window clears everything
  assert.deepEqual(line.series(), [null, null, null, null]);
});

test('a late reading lands in its own bucket while that bucket is kept', () => {
  const line = createTimeline({ bucketMs: 100, buckets: 3 });
  line.add(450, 3); // the window is now 200..499
  line.add(320, 7); // late, still in the window
  line.add(150, 9); // too old
  assert.deepEqual(line.series(), [null, 7, 3]);
});

test('an unknown fold is refused', () => {
  assert.throws(() => createTimeline({ fold: 'mean' }), /unknown fold/);
});

test('summary gives the latest bucket, the peak and the nearest-rank p95', () => {
  assert.deepEqual(summary([null, null]), { latest: null, peak: null, p95: null });
  const series = [null, ...Array.from({ length: 20 }, (_, i) => i + 1), null];
  assert.deepEqual(summary(series), { latest: 20, peak: 20, p95: 19 });
});

test('Alt+Shift+D toggles the overlay on any layout, and nothing else does', async () => {
  const { isToggle } = await import('../js/debug/overlay.js');
  const key = (extra) => ({ code: 'KeyD', altKey: true, shiftKey: true, ctrlKey: false, metaKey: false, ...extra });
  assert.ok(isToggle(key({ key: '∂' })), 'Option+Shift+D on a Mac');
  assert.ok(!isToggle(key({ shiftKey: false })));
  assert.ok(!isToggle(key({ metaKey: true })), 'Cmd+Option+Shift+D');
  assert.ok(!isToggle(key({ code: 'KeyF' })));
});
