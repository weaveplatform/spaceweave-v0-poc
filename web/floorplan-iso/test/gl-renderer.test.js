// The WebGL renderer against a recording stand-in for the context: what each
// change of state sends to the graphics card, and what it must not.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createGlRenderer } from '../js/gl/renderer.js';
import { toRgba } from '../js/gl/colours.js';
import { EDGE_BYTES, EDGE_LAYOUT, ENDS, VERTEX_LAYOUT, createRefs } from '../js/gl/buffers.js';
import { EDGE_ATTRIBUTES, EDGE_VERTEX, FACE_ATTRIBUTES, FACE_VERTEX, STATE, STATE_WIDTH } from '../js/gl/shaders.js';
import { WALL_BUILD_HEIGHT } from '../js/gl/span.js';
import { RENDERER_API } from '../js/render.js';
import { createFakeGl } from './fake-gl.mjs';
import { PALETTE, PLAN, STATE as PAGE, frameOf, parseColour, sceneBlocks } from './gl-fixture.mjs';

const UPLOADS = ['bufferData', 'bufferSubData', 'texImage2D', 'texSubImage2D'];
const BLOCK_PASSES = ['walls', 'leaves', 'furniture'];
const EDGE_PASSES = ['wall-edges', 'leaf-edges', 'furniture-edges'];

// A renderer as the scene leaves it before the first frame: made, given the
// skin, and sized.
function setup() {
  const gl = createFakeGl();
  const asked = [];
  const refs = createRefs(PLAN);
  const renderer = createGlRenderer({
    gl, plan: PLAN, refs, hooks: {}, parseColour, requestFrame: (callback) => asked.push(callback),
  });
  renderer.setPalette(PALETTE);
  // The frame the skin asked for finds nothing to draw yet.
  for (const callback of asked.splice(0)) callback();
  renderer.resize(1440, 1000, 1);
  const named = (from, ...names) => gl.calls.slice(from).filter((call) => names.includes(call.name));
  const blockPasses = () => renderer.debug.passes.filter((name) => BLOCK_PASSES.includes(name));
  const edgePasses = () => renderer.debug.passes.filter((name) => EDGE_PASSES.includes(name));
  // The last value a uniform was given since a point in the calls.
  const uniform = (from, name) => named(from, 'uniform1f', 'uniform2f', 'uniform4f')
    .filter((call) => call.args[0].uniform === name).at(-1)?.args.slice(1);
  return { gl, refs, renderer, asked, named, blockPasses, edgePasses, uniform, blocks: sceneBlocks() };
}

// The fixture skin's outline colour as the shader is given it.
const EDGE = toRgba(PALETTE.edge, parseColour);

// Outline records of the blocks that are not glazing: three to a side.
const opaqueRecords = (list) => list.filter((block) => block.mat !== 'glass').reduce((n, block) => n + 3 * block.poly.length, 0);

test('the WebGL renderer has every renderer member', () => {
  const { renderer } = setup();
  for (const member of RENDERER_API) assert.ok(member in renderer, member);
  assert.equal(renderer.wallBuildHeight, WALL_BUILD_HEIGHT);
  assert.deepEqual(renderer.pick(10, 10), { itemId: null, deskId: null, roomId: null });
  assert.deepEqual(Object.keys(renderer.debug).sort(),
    ['clientPoint', 'counters', 'coverage', 'loseContext', 'only', 'passes', 'pixel', 'restoreContext', 'setZoom']);
  assert.equal(renderer.debug.only, null);
  assert.equal(renderer.setPalette(PALETTE), undefined);
  for (const set of ['setEditSelection', 'setDeskSelection', 'setRoomSelection', 'setHoverRoom']) {
    assert.equal(renderer[set](null), undefined);
  }
});

test('the first frame sends each mesh and the state texture once', () => {
  const { gl, renderer, blocks, named } = setup();
  const drawn = renderer.draw(frameOf(blocks));
  assert.equal(named(0, 'bufferData').length, 9, 'a vertex, an index and an outline buffer for walls, leaves and furniture');
  assert.equal(named(0, 'texImage2D').length, 1);
  assert.equal(named(0, 'texSubImage2D').length, 0);
  const [state] = named(0, 'texImage2D');
  assert.deepEqual(state.args.slice(2, 5), [gl.R8UI, STATE_WIDTH, 1]);
  assert.deepEqual(renderer.debug.counters, {
    draws: 1, geometryUploads: 3,
    geometryBytes: named(0, 'bufferData').reduce((n, call) => n + call.args[1].byteLength, 0), stateUploads: 1,
    edges: opaqueRecords(blocks.walls.solids) + opaqueRecords(blocks.walls.leaves) + opaqueRecords(blocks.furniture),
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
  // One matrix, given to each program that places blocks.
  const matrices = named(from, 'uniformMatrix4fv');
  assert.deepEqual(matrices.map((call) => call.args[0].uniform), ['uMatrix', 'uMatrix']);
  assert.deepEqual([...matrices[1].args[2]], [...matrices[0].args[2]]);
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
  assert.equal(named(from, 'bufferData').length, 3);
  assert.equal(renderer.debug.counters.geometryUploads, 4);

  // A new array is a change as well, and a floor that has grown past a row
  // of reference numbers is given a taller texture.
  const many = Array.from({ length: STATE_WIDTH }, (_, i) => ({ ...blocks.furniture[0], itemId: `extra-${i}` }));
  const before = gl.calls.length;
  renderer.draw(frameOf({ walls: blocks.walls, furniture: many }));
  assert.equal(named(before, 'bufferData').length, 3);
  assert.deepEqual(named(before, 'texImage2D').map((call) => call.args[4]), [2]);
  assert.equal(renderer.debug.counters.edges,
    opaqueRecords(blocks.walls.solids) + opaqueRecords(blocks.walls.leaves) + opaqueRecords(many));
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
  assert.equal(again.buffers.length, 9);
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
  assert.equal(old.size, 6);
  for (const array of arrays(named(from, 'bindVertexArray'))) assert.ok(!old.has(array));
  // A new program has forgotten the skin: the outline colour is sent again,
  // and the outlines are drawn.
  assert.deepEqual(named(from, 'uniform4f').map((call) => call.args.slice(1)), [[...EDGE.slice(0, 3), PALETTE.edgeOpacity]]);
  assert.equal(named(from, 'drawArraysInstanced').length, 3);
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
  assert.equal(named(from, 'deleteBuffer').length, 9);
  assert.equal(named(from, 'deleteVertexArray').length, 6);
  assert.equal(named(from, 'deleteTexture').length, 1);
  assert.equal(named(from, 'deleteProgram').length, 2);
});

test('the outline pointers follow the record layout, one record an instance', () => {
  const { gl, renderer, blocks, named } = setup();
  renderer.draw(frameOf(blocks));
  assert.deepEqual(EDGE_ATTRIBUTES.map(([name]) => name), Object.keys(EDGE_LAYOUT));
  EDGE_ATTRIBUTES.forEach(([name, type], location) => {
    assert.ok(EDGE_VERTEX.includes(`layout(location = ${location}) in ${type} ${name};`), name);
  });
  // The shader's bit tests are the record's flags.
  for (const bit of [ENDS.A_TOP, ENDS.B_TOP, ENDS.ALWAYS]) assert.ok(EDGE_VERTEX.includes(`(aEnds & ${bit}u)`));
  // The walls' face pointers come first (eight), then their outline's.
  const float = named(0, 'vertexAttribPointer').slice(4, 10).map((call) => call.args);
  const integer = named(0, 'vertexAttribIPointer').slice(4, 8).map((call) => call.args);
  assert.deepEqual(float, [
    [0, 2, gl.FLOAT, false, EDGE_BYTES, 0], [1, 2, gl.FLOAT, false, EDGE_BYTES, 8], [2, 2, gl.FLOAT, false, EDGE_BYTES, 16],
    [3, 1, gl.FLOAT, false, EDGE_BYTES, 24], [5, 2, gl.SHORT, true, EDGE_BYTES, 32], [6, 2, gl.SHORT, true, EDGE_BYTES, 36],
  ]);
  assert.deepEqual(integer, [
    [4, 1, gl.UNSIGNED_INT, EDGE_BYTES, 28], [7, 1, gl.UNSIGNED_BYTE, EDGE_BYTES, 40],
    [8, 1, gl.UNSIGNED_BYTE, EDGE_BYTES, 41], [9, 1, gl.UNSIGNED_SHORT, EDGE_BYTES, 42],
  ]);
  assert.deepEqual(named(0, 'vertexAttribDivisor').slice(0, 10).map((call) => call.args),
    EDGE_ATTRIBUTES.map((_, location) => [location, 1]));
  assert.equal(named(0, 'vertexAttribDivisor').length, 30);
});

test('edges are drawn after offset faces, without depth writes', () => {
  const { gl, renderer, blocks } = setup();
  renderer.draw(frameOf(blocks));
  assert.deepEqual(renderer.debug.passes, [...BLOCK_PASSES, ...EDGE_PASSES]);

  // Replays the frame's calls, noting the state each draw was made under.
  const on = new Set();
  const now = { offset: null, mask: true, blend: null, depth: null };
  const draws = [];
  for (const { name, args } of gl.calls) {
    if (name === 'enable') on.add(args[0]);
    if (name === 'disable') on.delete(args[0]);
    if (name === 'polygonOffset') now.offset = args;
    if (name === 'depthMask') [now.mask] = args;
    if (name === 'blendFunc') now.blend = args;
    if (name === 'depthFunc') [now.depth] = args;
    if (name === 'drawElements' || name === 'drawArraysInstanced') draws.push({ name, args, ...now, on: new Set(on) });
  }
  assert.deepEqual(draws.map((draw) => draw.name),
    ['drawElements', 'drawElements', 'drawElements', 'drawArraysInstanced', 'drawArraysInstanced', 'drawArraysInstanced']);
  for (const face of draws.slice(0, 3)) {
    assert.ok(face.on.has(gl.POLYGON_OFFSET_FILL));
    assert.deepEqual(face.offset, [1, 1]);
    assert.equal(face.mask, true);
    assert.ok(!face.on.has(gl.BLEND));
  }
  const records = [blocks.walls.solids, blocks.walls.leaves, blocks.furniture].map(opaqueRecords);
  // Glazing's records are in the buffer and not in the count.
  assert.ok(blocks.walls.solids.some((block) => block.mat === 'glass'));
  draws.slice(3).forEach((edge, i) => {
    assert.deepEqual(edge.args, [gl.TRIANGLE_STRIP, 0, 4, records[i]]);
    assert.equal(edge.mask, false);
    assert.ok(edge.on.has(gl.DEPTH_TEST));
    assert.equal(edge.depth, gl.LEQUAL);
    assert.ok(edge.on.has(gl.BLEND));
    assert.deepEqual(edge.blend, [gl.ONE, gl.ONE_MINUS_SRC_ALPHA]);
    // The edges carry no bias of their own.
    assert.ok(!edge.on.has(gl.POLYGON_OFFSET_FILL));
  });
  assert.equal(renderer.debug.counters.edges, records.reduce((a, b) => a + b));
  assert.deepEqual(gl.calls.filter((call) => call.name === 'depthMask').at(-1).args, [true]);
  assert.ok(!on.has(gl.BLEND), 'blending is off again for the next frame\'s faces');
});

test('edge width is in device pixels and ignores zoom', () => {
  const { gl, renderer, blocks, asked, named, uniform } = setup();
  renderer.resize(1440, 1000, 2);
  renderer.draw(frameOf(blocks));
  assert.deepEqual(uniform(0, 'uEdgeWidth'), [0.6 * 2]);
  assert.deepEqual(uniform(0, 'uViewport'), [2880, 2000]);
  for (const k of [1, 8]) {
    const from = gl.calls.length;
    renderer.setZoom({ k, x: 10, y: 20 });
    asked.pop()();
    assert.equal(named(from, 'drawArraysInstanced').length, 3);
    assert.deepEqual(uniform(from, 'uEdgeWidth'), [0.6 * 2], `at a zoom of ${k}`);
  }
  // The width follows the display's density and the skin, nothing else.
  let from = gl.calls.length;
  renderer.resize(1440, 1000, 1);
  assert.deepEqual(uniform(from, 'uEdgeWidth'), [0.6]);
  renderer.setPalette({ ...PALETTE, edgeWidth: 1.1 });
  from = gl.calls.length;
  renderer.draw(frameOf(blocks));
  assert.deepEqual(uniform(from, 'uEdgeWidth'), [1.1]);
});

test('a palette change uploads no geometry', () => {
  const { gl, renderer, blocks, asked, named, uniform } = setup();
  renderer.draw(frameOf(blocks));
  assert.deepEqual(uniform(0, 'uEdgeColour'), [...EDGE.slice(0, 3), PALETTE.edgeOpacity]);
  const from = gl.calls.length;
  renderer.setPalette({ ...PALETTE, edge: '#38e1ff', edgeOpacity: 0.85 });
  assert.deepEqual(uniform(from, 'uEdgeColour'), [0x38 / 255, 0xe1 / 255, 1, 0.85]);
  assert.deepEqual(named(from, 'bufferData', 'bufferSubData'), []);
  assert.equal(asked.length, 1, 'one frame is asked for');
  assert.equal(named(from, 'drawElements').length, 0, 'nothing is drawn until the frame');
  // The colour went to the outline program, not to whichever was in use.
  assert.deepEqual(gl.calls.slice(from).map((call) => call.name), ['useProgram', 'uniform4f']);
  const firstEdges = gl.calls.findIndex((call) => call.name === 'drawArraysInstanced');
  const outlineProgram = gl.calls.slice(0, firstEdges).findLast((call) => call.name === 'useProgram').args[0];
  assert.equal(gl.calls[from].args[0], outlineProgram);

  asked[0]();
  assert.deepEqual(named(from, 'bufferData', 'bufferSubData'), []);
  assert.equal(named(from, 'drawArraysInstanced').length, 3);
  assert.equal(renderer.debug.counters.geometryUploads, 3);

  // A skin change while the context is lost is kept for the restore.
  renderer.contextLost();
  const lost = gl.calls.length;
  renderer.setPalette({ ...PALETTE, edge: '#ffffff', edgeOpacity: 0.5 });
  assert.equal(gl.calls.length, lost);
  renderer.contextRestored();
  assert.deepEqual(uniform(lost, 'uEdgeColour'), [1, 1, 1, 0.5]);
});

test('no edge pass at zero opacity', () => {
  const { gl, renderer, blocks, named, edgePasses } = setup();
  renderer.draw(frameOf(blocks));
  assert.deepEqual(edgePasses(), EDGE_PASSES);
  renderer.setPalette({ ...PALETTE, edgeOpacity: 0 });
  const from = gl.calls.length;
  renderer.draw(frameOf(blocks));
  assert.deepEqual(edgePasses(), []);
  assert.deepEqual(renderer.debug.passes, BLOCK_PASSES);
  assert.equal(named(from, 'drawArraysInstanced').length, 0);
  assert.equal(renderer.debug.counters.edges, 0);
  // Nothing is left changed for the faces: no blending, depth writes as they were.
  assert.deepEqual(named(from, 'depthMask', 'blendFunc'), []);
});

test('edge passes follow the toggles and the debug filter', () => {
  const { gl, renderer, blocks, named, edgePasses } = setup();
  renderer.draw(frameOf(blocks, { ...PAGE, doors: false }));
  assert.deepEqual(edgePasses(), ['wall-edges', 'furniture-edges']);
  renderer.draw(frameOf(blocks, { ...PAGE, furniture: false }));
  assert.deepEqual(edgePasses(), ['wall-edges', 'leaf-edges']);

  renderer.debug.only = 'blocks';
  renderer.draw(frameOf(blocks));
  assert.deepEqual(renderer.debug.passes, BLOCK_PASSES);
  assert.equal(renderer.debug.counters.edges, 0);

  // The lines alone, none hidden by a face that is not drawn.
  renderer.debug.only = 'edges';
  let from = gl.calls.length;
  assert.deepEqual(renderer.draw(frameOf(blocks)), { prisms: 0, faces: 0 });
  assert.deepEqual(renderer.debug.passes, EDGE_PASSES);
  assert.equal(named(from, 'drawElements').length, 0);
  const calls = gl.calls.slice(from);
  const off = calls.findIndex((call) => call.name === 'disable' && call.args[0] === gl.DEPTH_TEST);
  assert.ok(off >= 0 && off < calls.findIndex((call) => call.name === 'drawArraysInstanced'));

  // The next ordinary frame tests depth again.
  renderer.debug.only = null;
  from = gl.calls.length;
  renderer.draw(frameOf(blocks));
  assert.deepEqual(named(from, 'enable')[0].args, [gl.DEPTH_TEST]);
  assert.deepEqual(named(from, 'disable').map((call) => call.args[0]), [gl.POLYGON_OFFSET_FILL, gl.BLEND]);
});

test('the debug zoom moves the canvas as a zoom does', () => {
  const { gl, renderer, blocks, asked, named } = setup();
  renderer.draw(frameOf(blocks));
  const [before] = named(0, 'uniformMatrix4fv');
  const from = gl.calls.length;
  renderer.debug.setZoom({ k: 4, x: 0, y: 0 });
  assert.equal(asked.length, 1);
  asked[0]();
  assert.equal(named(from, 'uniformMatrix4fv')[0].args[2][0], before.args[2][0] * 4);
});
