// How the renderer paints a space's floor: a room solid by its use and
// finish, a zone as a tint of its use with a dashed edge (styles.css's
// .floors path.zone) and no tile grid. The scene itself needs a DOM and d3,
// so these are the pure parts it is built from.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { makeView } from '../js/projection.js';
import { SETTLE_MS, createGesture, createTipPlacer, isZone, layerTransform, selectedFill, selectionDelta, spaceClass, spaceFill, spaceTip, tileCell } from '../js/render.js';

const palette = {
  zone: { meet: '#a', work: '#b', social: '#c', service: '#d' },
  floor: { wood: '#w', tile: '#t' },
};
const mix = (a, b, t) => `${a}+${b}@${t}`;

test('a room is filled by its finish, or by its use', () => {
  const room = { zone: 'social', floor: 'carpet' };
  assert.equal(isZone(room), false);
  assert.equal(spaceClass(room), 'room');
  assert.equal(spaceFill(room, palette, mix), '#c');
  assert.equal(spaceFill({ ...room, floor: 'tile' }, palette, mix), '#t');
  assert.equal(spaceFill({ ...room, floor: 'wood' }, palette, mix), '#c+#w@0.45');
  assert.equal(spaceFill({ ...room, kind: 'room', floor: 'wood' }, palette, mix), '#c+#w@0.45');
});

test('a zone is a tint of its use whatever its finish', () => {
  const zone = { kind: 'zone', zone: 'work', floor: 'wood', area: 123.45 };
  assert.equal(isZone(zone), true);
  assert.equal(spaceClass(zone), 'zone');
  assert.equal(spaceFill(zone, palette, mix), '#b');
  assert.equal(spaceFill({ ...zone, floor: 'tile' }, palette, mix), '#b');
  assert.equal(spaceTip(zone), 'Work · open plan · 123.5 m²');
  assert.equal(spaceTip({ ...zone, kind: undefined }), 'Work · 123.5 m²');
});

test('the overlay tool draws a zone apart from a room', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'overlay-'));
  try {
    const kit = new URL('../js/plans/kit.js', import.meta.url).href;
    await writeFile(join(dir, 'plan.mjs'), `
      export { THICKNESS } from '${kit}';
      export const SOURCE = { url: 'x.png', credit: 't', title: 't', pxPerMetre: 10, originPx: [0, 0], sizePx: [100, 100] };
      export const WIDTH = 10, DEPTH = 10;
      export const walls = [];
      export const rooms = [
        { id: 'r', name: 'Office', zone: 'work', floor: 'carpet', polygon: [[0, 0], [4, 0], [4, 4], [0, 4]] },
        { id: 'z', name: 'Open plan', kind: 'zone', zone: 'work', floor: 'carpet', polygon: [[4, 0], [10, 0], [10, 10], [4, 10]] },
      ];
      export const furniture = [];
    `);
    await writeFile(join(dir, 'x.png'), Buffer.from('89504e470d0a1a0a', 'hex'));
    const tool = fileURLToPath(new URL('../tools/overlay.mjs', import.meta.url));
    await promisify(execFile)(process.execPath, [tool, join(dir, 'plan.mjs'), join(dir, 'x.png'), join(dir, 'out.svg')]);
    const svg = await readFile(join(dir, 'out.svg'), 'utf8');
    assert.match(svg, /stroke="#7b3fe4" stroke-width="2" stroke-dasharray="6 4"/);
    assert.match(svg, /stroke="#e377c2" stroke-width="2" stroke-dasharray="2 4"/);
    assert.match(svg, /fill="#e377c2"[^>]*font-style="italic">Open plan</);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test('a selected face is brightened and saturated without a filter', () => {
  assert.equal(selectedFill('#808080'), '#939393');
  assert.equal(selectedFill('#ffffff'), '#ffffff');
  assert.equal(selectedFill('#000000'), '#000000');
  const out = selectedFill('#c99b6d').slice(1).match(/../g).map((h) => parseInt(h, 16));
  assert.ok(Math.max(...out) - Math.min(...out) > 106);
  assert.equal(selectedFill('url(#hatch-dark)'), 'url(#hatch-dark)');
});

test('the gesture layer maps the drawn transform onto the current one', () => {
  assert.equal(layerTransform({ x: 10, y: 20, k: 2 }, { x: 10, y: 20, k: 2 }), 'translate(0px, 0px) scale(1)');
  assert.equal(layerTransform({ x: 10, y: 20, k: 2 }, { x: 40, y: 35, k: 2 }), 'translate(30px, 15px) scale(1)');
  assert.equal(layerTransform({ x: 0, y: 0, k: 1 }, { x: -100, y: -50, k: 2 }), 'translate(-100px, -50px) scale(2)');
  // A zoom about a point other than the origin: the drawn origin (10, 20)
  // has to land on the current one (-30, -40) once scaled by 4 / 2.
  assert.equal(layerTransform({ x: 10, y: 20, k: 2 }, { x: -30, y: -40, k: 4 }), 'translate(-50px, -80px) scale(2)');
});

test('a gesture starts on movement, settles once, and only a wheel zoom waits to settle', () => {
  // Fake timers: armed holds the pending callbacks by handle.
  const phases = [], armed = new Map(), delays = [];
  let handle = 0;
  const gesture = createGesture({
    settleMs: SETTLE_MS,
    onPhase: (phase) => phases.push(phase),
    setTimer: (fn, ms) => { armed.set(++handle, fn); delays.push(ms); return handle; },
    clearTimer: (h) => { armed.delete(h); },
  });
  const fire = () => { const [[h, fn]] = armed; armed.delete(h); fn(); };
  const took = () => phases.splice(0);

  // The wait has to end before d3-zoom's own 150 ms wheel idle.
  assert.ok(SETTLE_MS > 0 && SETTLE_MS < 150);

  // idle: a release (a press and release with no movement) is not a gesture.
  assert.equal(gesture.active, false);
  gesture.release(false);
  gesture.release(true);
  gesture.flush();
  assert.deepEqual(took(), []);
  assert.equal(armed.size, 0);
  assert.equal(gesture.active, false);

  // idle -> moving, and further movement changes nothing.
  gesture.move();
  assert.deepEqual(took(), ['start']);
  assert.equal(gesture.active, true);
  gesture.move();
  assert.deepEqual(took(), []);

  // moving -> idle: a drag or a tween settles as it ends, with no timer.
  gesture.release(false);
  assert.deepEqual(took(), ['release', 'settle']);
  assert.equal(gesture.active, false);
  assert.equal(armed.size, 0);

  // moving -> released: a wheel zoom waits settleMs.
  gesture.move();
  gesture.release(true);
  assert.deepEqual(took(), ['start', 'release']);
  assert.equal(gesture.active, true);
  assert.equal(armed.size, 1);
  assert.deepEqual(delays, [SETTLE_MS]);

  // released: another release is ignored and the same timer stays armed.
  const waiting = [...armed.keys()];
  gesture.release(false);
  gesture.release(true);
  assert.deepEqual(took(), []);
  assert.deepEqual([...armed.keys()], waiting);
  assert.deepEqual(delays, [SETTLE_MS]);
  assert.equal(gesture.active, true);

  // released -> moving: movement resumes and the wait is cancelled.
  gesture.move();
  assert.deepEqual(took(), ['resume']);
  assert.equal(armed.size, 0);
  assert.equal(gesture.active, true);

  // released -> idle when the timer fires.
  gesture.release(true);
  assert.deepEqual(took(), ['release']);
  fire();
  assert.deepEqual(took(), ['settle']);
  assert.equal(gesture.active, false);
  assert.equal(armed.size, 0);

  // flush while moving releases and settles at once.
  gesture.move();
  gesture.flush();
  assert.deepEqual(took(), ['start', 'release', 'settle']);
  assert.equal(gesture.active, false);
  assert.equal(armed.size, 0);

  // flush while released cancels the wait and settles, without a second release.
  gesture.move();
  gesture.release(true);
  assert.equal(armed.size, 1);
  gesture.flush();
  assert.deepEqual(took(), ['start', 'release', 'settle']);
  assert.equal(gesture.active, false);
  assert.equal(armed.size, 0);

  // Every start has exactly one settle, whatever the path between them.
  const all = [];
  const counted = createGesture({
    settleMs: SETTLE_MS,
    onPhase: (phase) => all.push(phase),
    setTimer: (fn) => { armed.set(++handle, fn); return handle; },
    clearTimer: (h) => { armed.delete(h); },
  });
  counted.move(); counted.release(false);
  counted.move(); counted.release(true); counted.release(true); counted.move(); counted.release(true); fire();
  counted.move(); counted.release(true); counted.flush();
  counted.move(); counted.flush(); counted.flush();
  assert.equal(all.filter((p) => p === 'start').length, 4);
  assert.equal(all.filter((p) => p === 'settle').length, 4);
  let open = false;
  for (const phase of all) {
    if (phase === 'start') { assert.equal(open, false); open = true; }
    if (phase === 'settle') { assert.equal(open, true); open = false; }
  }
  assert.equal(open, false);
  assert.equal(armed.size, 0);
});

test('a tile cell keeps its grid lines one width on screen', () => {
  const near = (actual, expected) => assert.ok(Math.abs(actual - expected) <= 1e-9, `${actual} is not ${expected}`);

  // From above a 0.3 m tile is a 12 px square, and a 0.6 px line is a
  // twentieth of it.
  const plan = makeView({ theta: 0, phi: 90 });
  const flat = tileCell(plan, 1);
  near(flat.a, 12); near(flat.d, 12);
  near(flat.b, 0); near(flat.c, 0);
  near(flat.wx, 0.05); near(flat.wy, 0.05);
  const zoomed = tileCell(plan, 2);
  near(zoomed.wx, 0.025); near(zoomed.wy, 0.025);

  // Tilted, a tile is a parallelogram: a line's width is measured square to
  // it, which is the tile's area over the edge the line runs along.
  const iso = makeView({ theta: -45, phi: 35.26 });
  for (const k of [1, 4]) {
    const { a, b, c, d, wx, wy } = tileCell(iso, k);
    near(wx * Math.abs(a * d - b * c) / Math.hypot(c, d), 0.6 / k);
    near(wy * Math.abs(a * d - b * c) / Math.hypot(a, b), 0.6 / k);
  }
});

test('the tooltip is measured once and written once a frame', () => {
  const calls = [];
  let pending = null;
  const placer = createTipPlacer({
    read: (request) => { calls.push(['read', request]); return [1, 2]; },
    write: (request, position) => calls.push(['write', request, position]),
    frame: (fn) => { pending = fn; return 7; },
    cancel: (id) => { calls.push(['cancel', id]); pending = null; },
  });
  placer.show('a'); placer.show('b'); placer.show('c');
  assert.deepEqual(calls, []);
  pending();
  assert.deepEqual(calls, [['read', 'c'], ['write', 'c', [1, 2]]]);

  calls.length = 0;
  placer.show('d');
  placer.hide();
  assert.deepEqual(calls, [['cancel', 7], ['write', null, undefined]]);
  assert.equal(pending, null);
});

test('a selection change names only the items added and removed', () => {
  assert.deepEqual(selectionDelta(new Set(['a', 'b']), new Set(['b', 'c'])), { added: ['c'], removed: ['a'] });
  assert.deepEqual(selectionDelta(new Set(['a', 'b']), new Set(['b', 'a'])), { added: [], removed: [] });
});
