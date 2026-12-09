// The WebGL renderer's GPU timer against the recording stand-in: which query
// calls each paint makes, and what reaches the overlay.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createGlRenderer } from '../js/gl/renderer.js';
import { createGpuTimer } from '../js/gl/gpu-timer.js';
import { createRefs } from '../js/gl/buffers.js';
import { createFakeGl } from './fake-gl.mjs';
import { PALETTE, PLAN, frameOf, mixColour, parseColour, sceneBlocks } from './gl-fixture.mjs';

const QUERY_CALLS = ['createQuery', 'beginQuery', 'endQuery'];
const DRAWS = ['drawElements', 'drawArraysInstanced'];
const UPLOADS = ['bufferData', 'bufferSubData', 'texImage2D', 'texSubImage2D'];

// A renderer sized and skinned, as the scene leaves it, with the timer made
// as mountGlRenderer makes it. Its first frame is not drawn yet.
function setup({ timer = true, onGpu, active } = {}) {
  const gl = createFakeGl({ timer });
  const reported = [];
  const listener = onGpu === undefined ? (ms) => reported.push(ms) : onGpu;
  const gpu = createGpuTimer(gl, { onGpu: listener, active });
  const renderer = createGlRenderer({
    gl, plan: PLAN, refs: createRefs(PLAN), hooks: {}, parseColour, mixColour, requestFrame: () => {}, gpu,
  });
  renderer.setPalette(PALETTE);
  renderer.resize(1440, 1000, 1);
  const blocks = sceneBlocks();
  const paint = () => renderer.draw(frameOf(blocks));
  const named = (from, ...names) => gl.calls.slice(from).filter((call) => names.includes(call.name));
  // The queries begun since a point in the calls and not deleted since.
  const live = (from = 0) => {
    const deleted = new Set(named(from, 'deleteQuery').map((call) => call.args[0]));
    return named(from, 'beginQuery').map((call) => call.args[1]).filter((q) => !deleted.has(q));
  };
  return { gl, renderer, reported, paint, named, live };
}

test('no query without onGpu or the extension', () => {
  for (const options of [{ onGpu: null }, { timer: false }]) {
    const { renderer, paint, named } = setup(options);
    assert.equal(renderer.gpuTimed, false);
    paint();
    paint();
    assert.deepEqual(named(0, ...QUERY_CALLS), []);
  }
  assert.equal(createGpuTimer(createFakeGl({ timer: true }), {}), null);
  assert.equal(createGpuTimer(createFakeGl(), { onGpu: () => {} }), null);
});

test('each active paint is timed and reported on the next', () => {
  const { gl, renderer, reported, paint } = setup();
  assert.equal(renderer.gpuTimed, true);
  for (let frame = 0; frame < 3; frame++) {
    const from = gl.calls.length;
    paint();
    const calls = gl.calls.slice(from);
    const at = (name) => calls.findIndex((call) => call.name === name);
    const begins = calls.filter((call) => call.name === 'beginQuery');
    const ends = calls.filter((call) => call.name === 'endQuery');
    assert.equal(begins.length, 1, 'one beginQuery a paint');
    assert.equal(ends.length, 1, 'one endQuery a paint');
    assert.equal(begins[0].args[0], 0x88BF);
    assert.equal(ends[0].args[0], 0x88BF);
    // The clear and every draw call lie inside the query; no upload does.
    const begin = at('beginQuery');
    const end = at('endQuery');
    assert.ok(begin < at('clear'), 'the clear is timed');
    calls.forEach((call, i) => {
      if (DRAWS.includes(call.name)) assert.ok(begin < i && i < end, `${call.name} is timed`);
      if (UPLOADS.includes(call.name)) assert.ok(i < begin, `${call.name} is not timed`);
    });
    // The first paint has nothing earlier to collect; each later one collects
    // the paint before it, before it starts its own query.
    assert.deepEqual(reported, Array(frame).fill(2));
  }
});

test('no query while the overlay is closed', () => {
  let open = false;
  const { gl, reported, paint, named } = setup({ active: () => open });
  paint();
  paint();
  assert.deepEqual(named(0, ...QUERY_CALLS), []);
  open = true;
  const from = gl.calls.length;
  paint();
  assert.equal(named(from, 'beginQuery').length, 1);
  open = false;
  const closed = gl.calls.length;
  paint();
  assert.deepEqual(named(closed, ...QUERY_CALLS), [], 'a closed overlay starts no query');
  // The query from while it was open is still collected.
  assert.deepEqual(reported, [2]);
});

test('at most four queries pend and a skipped begin ends nothing', () => {
  const { gl, reported, paint, named, live } = setup();
  gl.available = false;
  for (let frame = 0; frame < 6; frame++) paint();
  assert.equal(named(0, 'createQuery').length, 4);
  assert.equal(named(0, 'beginQuery').length, 4);
  assert.equal(named(0, 'endQuery').length, 4, 'no endQuery without its beginQuery');
  assert.equal(live().length, 4);
  assert.deepEqual(reported, []);
  // When the results arrive, all four are reported in order and timing goes on.
  gl.available = true;
  paint();
  assert.deepEqual(reported, [2, 2, 2, 2]);
  assert.equal(live().length, 1);
});

test('a disjoint GPU drops pending results', () => {
  const { gl, reported, paint, live } = setup();
  gl.available = false;
  paint();
  paint();
  assert.equal(live().length, 2);
  gl.available = true;
  gl.disjoint = true;
  paint();
  assert.deepEqual(reported, [], 'nothing measured across a disjoint event is reported');
  // The two pending are deleted; the third paint's own query is new.
  assert.equal(live().length, 1);
  gl.disjoint = false;
  paint();
  assert.deepEqual(reported, [2]);
});

test('reset and destroy leave nothing pending', () => {
  const { gl, renderer, reported, paint, named, live } = setup();
  gl.available = false;
  paint();
  paint();
  const old = live();
  assert.equal(old.length, 2);

  // A lost context's queries are forgotten, not deleted: they belong to it.
  // The restore paints at once, and that paint is timed afresh.
  renderer.contextLost();
  const lost = gl.calls.length;
  renderer.contextRestored();
  assert.deepEqual(named(lost, 'deleteQuery'), []);
  assert.equal(live(lost).length, 1);
  gl.available = true;
  const restored = gl.calls.length;
  paint();
  // Only the restore's own paint is reported; the lost ones are never read.
  assert.deepEqual(reported, [2]);
  for (const call of named(restored, 'getQueryParameter')) assert.ok(!old.includes(call.args[0]), 'a lost query is never read');

  // destroy deletes every query still pending.
  gl.available = false;
  const before = gl.calls.length;
  paint();
  const pending = live(lost);
  assert.equal(pending.length, 2);
  renderer.destroy();
  assert.deepEqual(named(before, 'deleteQuery').map((call) => call.args[0]), pending);
  assert.deepEqual(live(lost), []);
});
