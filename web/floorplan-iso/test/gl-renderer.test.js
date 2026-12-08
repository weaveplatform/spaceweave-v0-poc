// The WebGL renderer against a recording stand-in for the context: what each
// change of state sends to the graphics card, and what it must not.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createGlRenderer } from '../js/gl/renderer.js';
import { VERTEX_LAYOUT, createRefs } from '../js/gl/buffers.js';
import { FACE_ATTRIBUTES, FACE_VERTEX, STATE, STATE_WIDTH } from '../js/gl/shaders.js';
import { WALL_BUILD_HEIGHT } from '../js/gl/span.js';
import { RENDERER_API } from '../js/render.js';
import { createFakeGl } from './fake-gl.mjs';
import { PLAN, STATE as PAGE, frameOf, sceneBlocks } from './gl-fixture.mjs';

const UPLOADS = ['bufferData', 'bufferSubData', 'texImage2D', 'texSubImage2D'];
const BLOCK_PASSES = ['walls', 'leaves', 'furniture'];

function setup() {
  const gl = createFakeGl();
  const asked = [];
  const refs = createRefs(PLAN);
  const renderer = createGlRenderer({ gl, plan: PLAN, refs, hooks: {}, requestFrame: (callback) => asked.push(callback) });
  renderer.resize(1440, 1000, 1);
  const named = (from, ...names) => gl.calls.slice(from).filter((call) => names.includes(call.name));
  const blockPasses = () => renderer.debug.passes.filter((name) => BLOCK_PASSES.includes(name));
  return { gl, refs, renderer, asked, named, blockPasses, blocks: sceneBlocks() };
}

test('the WebGL renderer has every renderer member', () => {
  const { renderer } = setup();
  for (const member of RENDERER_API) assert.ok(member in renderer, member);
  assert.equal(renderer.wallBuildHeight, WALL_BUILD_HEIGHT);
  assert.deepEqual(renderer.pick(10, 10), { itemId: null, deskId: null, roomId: null });
  assert.deepEqual(Object.keys(renderer.debug).sort(),
    ['clientPoint', 'counters', 'coverage', 'loseContext', 'only', 'passes', 'pixel', 'restoreContext']);
  assert.equal(renderer.debug.only, null);
  for (const set of ['setPalette', 'setEditSelection', 'setDeskSelection', 'setRoomSelection', 'setHoverRoom']) {
    assert.equal(renderer[set](null), undefined);
  }
});

test('the first frame sends each mesh and the state texture once', () => {
  const { gl, renderer, blocks, named } = setup();
  const drawn = renderer.draw(frameOf(blocks));
  assert.equal(named(0, 'bufferData').length, 6, 'a vertex and an index buffer for walls, leaves and furniture');
  assert.equal(named(0, 'texImage2D').length, 1);
  assert.equal(named(0, 'texSubImage2D').length, 0);
  const [state] = named(0, 'texImage2D');
  assert.deepEqual(state.args.slice(2, 5), [gl.R8UI, STATE_WIDTH, 1]);
  assert.deepEqual(renderer.debug.counters, {
    draws: 1, geometryUploads: 3,
    geometryBytes: named(0, 'bufferData').reduce((n, call) => n + call.args[1].byteLength, 0), stateUploads: 1,
  });

  // Glazing is neither drawn nor counted until it has a pass of its own.
  const opaque = (list) => list.filter((block) => block.mat !== 'glass');
  assert.ok(blocks.walls.solids.some((block) => block.mat === 'glass'));
  const draws = named(0, 'drawElements');
  assert.equal(draws.length, 3);
  assert.equal(drawn.prisms, opaque(blocks.walls.solids).length + blocks.walls.leaves.length + blocks.furniture.length);
  assert.equal(drawn.faces, draws.reduce((n, call) => n + call.args[1], 0) / 3);
  const sides = (list) => opaque(list).reduce((n, block) => n + 9 * block.poly.length - 6, 0);
  assert.deepEqual(draws.map((call) => call.args), [
    [gl.TRIANGLES, sides(blocks.walls.solids), gl.UNSIGNED_INT, 0],
    [gl.TRIANGLES, sides(blocks.walls.leaves), gl.UNSIGNED_INT, 0],
    [gl.TRIANGLES, sides(blocks.furniture), gl.UNSIGNED_INT, 0],
  ]);

  // Depth comes from the depth buffer, cleared to the far plane each frame.
  assert.deepEqual(named(0, 'clearColor')[0].args, [0, 0, 0, 0]);
  assert.deepEqual(named(0, 'clearDepth')[0].args, [1]);
  assert.deepEqual(named(0, 'enable')[0].args, [gl.DEPTH_TEST]);
  assert.deepEqual(named(0, 'depthFunc')[0].args, [gl.LEQUAL]);
  assert.equal(named(0, 'getError').length, 0);
});

test('the attribute pointers follow the vertex layout', () => {
  const { gl, renderer, blocks, named } = setup();
  renderer.draw(frameOf(blocks));
  assert.deepEqual(FACE_ATTRIBUTES.map(([name]) => name), Object.keys(VERTEX_LAYOUT));
  FACE_ATTRIBUTES.forEach(([name, type], location) => {
    assert.ok(FACE_VERTEX.includes(`layout(location = ${location}) in ${type} ${name};`), name);
  });
  const float = named(0, 'vertexAttribPointer').slice(0, 4).map((call) => call.args);
  const integer = named(0, 'vertexAttribIPointer').slice(0, 4).map((call) => call.args);
  assert.deepEqual(float, [
    [0, 2, gl.FLOAT, false, 32, 0], [1, 2, gl.FLOAT, false, 32, 8], [2, 1, gl.FLOAT, false, 32, 16],
    [4, 2, gl.SHORT, true, 32, 24],
  ]);
  assert.deepEqual(integer, [
    [3, 1, gl.UNSIGNED_INT, 32, 20], [5, 1, gl.UNSIGNED_SHORT, 32, 28],
    [6, 1, gl.UNSIGNED_BYTE, 32, 30], [7, 1, gl.UNSIGNED_BYTE, 32, 31],
  ]);
});

test('view, height and build changes upload nothing', () => {
  const { gl, renderer, blocks, named } = setup();
  renderer.draw(frameOf(blocks));
  const from = gl.calls.length;
  const changes = [{ theta: 30 }, { phi: 70 }, { wallHeight: 1.1 }, { cutHeight: 1 }, { build: 0.4 }];
  const sent = new Map();
  for (const change of changes) {
    const before = gl.calls.length;
    renderer.draw(frameOf(blocks, { ...PAGE, ...change }));
    for (const call of named(before, 'uniform1f', 'uniform2f', 'uniformMatrix4fv')) {
      const key = call.args[0].uniform;
      sent.set(key, (sent.get(key) ?? new Set()).add(JSON.stringify([...call.args.slice(1)].map((a) => (a?.length ? [...a] : a)))));
    }
  }
  assert.deepEqual(named(from, ...UPLOADS), []);
  assert.equal(named(from, 'drawElements').length, 15);
  // Each change reached the card as a number.
  for (const uniform of ['uMatrix', 'uToViewer', 'uTurn', 'uWallHeight', 'uBuild']) {
    assert.ok(sent.get(uniform).size > 1, `${uniform} changed`);
  }
  // cutSettings holds the cut height to the wall height, so it moves with either.
  assert.ok(sent.get('uCutHeight').size > 1);
  assert.equal(renderer.debug.counters.geometryUploads, 3);
  assert.equal(renderer.debug.counters.stateUploads, 1);
});

test('a new cut set uploads the state texture only', () => {
  const { gl, refs, renderer, blocks, named } = setup();
  const cutaway = { ...PAGE, cutaway: true };
  renderer.draw(frameOf(blocks, cutaway, new Set()));
  let from = gl.calls.length;
  const first = new Set(['north', 'mid']);
  renderer.draw(frameOf(blocks, cutaway, first));
  assert.deepEqual(named(from, ...UPLOADS).map((call) => call.name), ['texSubImage2D']);
  let [sub] = named(from, 'texSubImage2D');
  assert.deepEqual(sub.args.slice(2, 6), [0, 0, STATE_WIDTH, 1]);
  const cutRefs = (bytes) => [...bytes].flatMap((byte, ref) => (byte & STATE.CUT ? [ref] : []));
  assert.deepEqual(cutRefs(sub.args[8]), [refs.wall('north'), refs.wall('mid')].sort((a, b) => a - b));

  // The same set again is the same texture.
  from = gl.calls.length;
  renderer.draw(frameOf(blocks, cutaway, first));
  assert.deepEqual(named(from, ...UPLOADS), []);

  // The previous set's bits are cleared, and an id that is no wall sets none.
  from = gl.calls.length;
  renderer.draw(frameOf(blocks, cutaway, new Set(['east', 'no-such-wall'])));
  assert.deepEqual(named(from, ...UPLOADS).map((call) => call.name), ['texSubImage2D']);
  [sub] = named(from, 'texSubImage2D');
  assert.deepEqual(cutRefs(sub.args[8]), [refs.wall('east')]);

  from = gl.calls.length;
  renderer.draw(frameOf(blocks, PAGE, null));
  assert.deepEqual(named(from, ...UPLOADS).map((call) => call.name), ['texSubImage2D']);
  assert.deepEqual(cutRefs(named(from, 'texSubImage2D')[0].args[8]), []);
  assert.equal(renderer.debug.counters.stateUploads, 4);
  assert.equal(renderer.debug.counters.geometryUploads, 3);
});

test('toggles choose ranges', () => {
  const { gl, renderer, blocks, named, blockPasses } = setup();
  renderer.draw(frameOf(blocks));
  assert.deepEqual(blockPasses(), ['walls', 'leaves', 'furniture']);
  const from = gl.calls.length;
  renderer.draw(frameOf(blocks, { ...PAGE, doors: false }));
  assert.deepEqual(blockPasses(), ['walls', 'furniture']);
  renderer.draw(frameOf(blocks, { ...PAGE, furniture: false }));
  assert.deepEqual(blockPasses(), ['walls', 'leaves']);
  renderer.draw(frameOf(blocks, { ...PAGE, doors: false, furniture: false }));
  assert.deepEqual(blockPasses(), ['walls']);
  assert.equal(named(from, 'drawElements').length, 2 + 2 + 1);
  assert.deepEqual(named(from, 'bufferData'), []);

  // Measuring the blocks alone keeps the three block passes.
  renderer.debug.only = 'blocks';
  renderer.draw(frameOf(blocks));
  assert.deepEqual(renderer.debug.passes, ['walls', 'leaves', 'furniture']);
});

test('zoom redraws with a new matrix', () => {
  const { gl, renderer, blocks, asked, named } = setup();
  const state = { ...PAGE };
  renderer.draw(frameOf(blocks, state));
  const [before] = named(0, 'uniformMatrix4fv');
  const from = gl.calls.length;
  renderer.setZoom({ k: 2, x: 300, y: 120 });
  assert.equal(asked.length, 1, 'one frame is asked for');
  assert.equal(gl.calls.length, from, 'nothing is drawn until the frame');
  // The page's state moves on under a tween; the redraw shows the frame that was drawn.
  state.build = 0.2;
  state.wallHeight = 0.5;
  asked[0]();
  const matrices = named(from, 'uniformMatrix4fv');
  assert.equal(matrices.length, 1);
  assert.notDeepEqual([...matrices[0].args[2]], [...before.args[2]]);
  assert.equal(matrices[0].args[2][0], before.args[2][0] * 2, 'scaled by the zoom');
  assert.deepEqual(named(from, ...UPLOADS), []);
  assert.equal(named(from, 'drawElements').length, 3);
  const value = (uniform) => named(from, 'uniform1f').find((call) => call.args[0].uniform === uniform).args[1];
  assert.equal(value('uBuild'), 1);
  assert.equal(value('uWallHeight'), PAGE.wallHeight);

  // A full draw in the same frame makes the redraw it asked for unnecessary.
  renderer.setZoom({ k: 3, x: 0, y: 0 });
  renderer.draw(frameOf(blocks));
  const after = gl.calls.length;
  asked[1]();
  assert.equal(gl.calls.length, after);
});

test('a furniture change rebuilds the furniture mesh and nothing else', () => {
  const { gl, renderer, blocks, named } = setup();
  renderer.draw(frameOf(blocks));
  const from = gl.calls.length;
  renderer.furnitureChanged(new Set(['f-1']));
  renderer.draw(frameOf(blocks));
  assert.equal(named(from, 'bufferData').length, 2);
  assert.equal(renderer.debug.counters.geometryUploads, 4);

  // A new array is a change as well, and a floor that has grown past a row
  // of reference numbers is given a taller texture.
  const many = Array.from({ length: STATE_WIDTH }, (_, i) => ({ ...blocks.furniture[0], itemId: `extra-${i}` }));
  const before = gl.calls.length;
  renderer.draw(frameOf({ walls: blocks.walls, furniture: many }));
  assert.equal(named(before, 'bufferData').length, 2);
  assert.deepEqual(named(before, 'texImage2D').map((call) => call.args[4]), [2]);
});

test('resizing sets the drawing buffer and redraws', () => {
  const { gl, renderer, blocks, named } = setup();
  assert.deepEqual([gl.canvas.width, gl.canvas.height], [1440, 1000]);
  assert.equal(named(0, 'drawElements').length, 0, 'nothing to redraw before the first frame');
  renderer.draw(frameOf(blocks));
  let from = gl.calls.length;
  renderer.resize(1440, 1000, 2);
  assert.deepEqual([gl.canvas.width, gl.canvas.height], [2880, 2000]);
  assert.deepEqual(named(from, 'viewport')[0].args, [0, 0, 2880, 2000]);
  assert.equal(named(from, 'drawElements').length, 3);
  assert.deepEqual(named(from, ...UPLOADS), []);
  // The fake allows 4096: a larger stage is drawn at the largest size allowed.
  renderer.resize(3000, 1000, 2);
  assert.deepEqual([gl.canvas.width, gl.canvas.height], [4096, 2000]);
  from = gl.calls.length;
  renderer.resize(3000, 1000, 2);
  assert.equal(gl.calls.length, from, 'the same size again clears and draws nothing');
});

test('a restored context is rebuilt from kept arrays', () => {
  const { gl, renderer, blocks, named } = setup();
  const cut = new Set(['north']);
  renderer.draw(frameOf(blocks, { ...PAGE, cutaway: true }, cut));
  const first = { buffers: named(0, 'bufferData'), state: named(0, 'texImage2D') };
  const programs = named(0, 'createProgram').length;

  renderer.contextLost();
  let from = gl.calls.length;
  assert.deepEqual(renderer.draw(frameOf(blocks, { ...PAGE, cutaway: true, theta: 20 }, cut)), { prisms: 0, faces: 0 });
  renderer.setZoom({ k: 2, x: 0, y: 0 });
  assert.equal(gl.calls.length, from, 'a lost context is not drawn to');

  from = gl.calls.length;
  renderer.contextRestored();
  assert.equal(named(from, 'createProgram').length, programs);
  const again = { buffers: named(from, 'bufferData'), state: named(from, 'texImage2D') };
  assert.equal(again.buffers.length, 6);
  // The very arrays of the first upload, not copies read back from the card.
  again.buffers.forEach((call, i) => assert.equal(call.args[1], first.buffers[i].args[1]));
  assert.equal(again.state.length, 1);
  assert.equal(again.state[0].args[8], first.state[0].args[8]);
  assert.equal(named(from, 'readPixels').length + named(from, 'getBufferSubData').length, 0);
  assert.equal(named(from, 'drawElements').length, 3);
  assert.deepEqual(named(from, 'viewport')[0].args, [0, 0, 1440, 1000]);
  // The handles of the lost context are not used on the new one.
  const arrays = (calls) => calls.map((call) => call.args[0]).filter(Boolean);
  const old = new Set(arrays(gl.calls.slice(0, from).filter((call) => call.name === 'bindVertexArray')));
  assert.equal(old.size, 3);
  for (const array of arrays(named(from, 'bindVertexArray'))) assert.ok(!old.has(array));
  // The redraw is of the last frame given, lost or not.
  const turn = named(from, 'uniform2f').find((call) => call.args[0].uniform === 'uTurn');
  assert.ok(Math.abs(turn.args[1] - Math.cos((20 * Math.PI) / 180)) < 1e-12);
});

test('the test hooks reach the lost-context extension and destroy frees the card', () => {
  const { gl, renderer, blocks, named } = setup();
  renderer.draw(frameOf(blocks));
  renderer.debug.loseContext();
  renderer.debug.restoreContext();
  assert.deepEqual(named(0, 'loseContext', 'restoreContext').map((call) => call.name), ['loseContext', 'restoreContext']);
  const from = gl.calls.length;
  renderer.destroy();
  assert.equal(named(from, 'deleteBuffer').length, 6);
  assert.equal(named(from, 'deleteVertexArray').length, 3);
  assert.equal(named(from, 'deleteTexture').length, 1);
  assert.equal(named(from, 'deleteProgram').length, 1);
});
