// The WebGL renderer against a recording stand-in for the context: what each
// change of state sends to the graphics card, and what it must not.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createGlRenderer, mountGlRenderer } from '../js/gl/renderer.js';
import { toRgba } from '../js/gl/colours.js';
import {
  EDGE_BYTES, EDGE_LAYOUT, ENDS, VERTEX_BYTES, VERTEX_LAYOUT, blockMesh, createRefs, edgeRecords,
} from '../js/gl/buffers.js';
import { COLOUR_ROW, colourTable } from '../js/gl/colours.js';
import { SHADOW_OFFSETS, groundMesh } from '../js/gl/ground.js';
import { SELECTED_BRIGHTNESS, SELECTED_SATURATION } from '../js/frame.js';
import { floorFootprint } from '../js/geometry.js';
import { clipMatrix, depthRangeOf, pictureMatrix } from '../js/gl/matrix.js';
import { encodeRef, multiply, pickMatrix } from '../js/gl/picking.js';
import { EDGE_ATTRIBUTES, EDGE_VERTEX, FACE_ATTRIBUTES, FACE_VERTEX, STATE, STATE_WIDTH } from '../js/gl/shaders.js';
import { WALL_BUILD_HEIGHT, shaderSpan } from '../js/gl/span.js';
import { RENDERER_API } from '../js/render.js';
import { createFakeGl } from './fake-gl.mjs';
import { PALETTE, PLAN, STATE as PAGE, byItem, frameOf, itemBlocks, mixColour, parseColour, sceneBlocks } from './gl-fixture.mjs';

const UPLOADS = ['bufferData', 'bufferSubData', 'texImage2D', 'texSubImage2D'];
const BLOCK_PASSES = ['walls', 'leaves', 'furniture'];
const EDGE_PASSES = ['wall-edges', 'leaf-edges', 'furniture-edges'];
// One entry per draw call. The fixture's ground: the slab (void floor, sides
// and top in one call) and its outline, the room floors and the outlines of
// the rooms and of the zone, and the floor patch.
const GROUND_PASSES = ['ground', 'ground-edges', 'ground', 'ground-edges', 'ground-edges', 'ground'];
// Of the fixture's blocks only walls are glazing: a window pane and a screen.
const GLASS_PASSES = ['glass', 'glass-edges'];
const GROUND = groundMesh({ footprint: floorFootprint(PLAN), rooms: PLAN.rooms, patches: PLAN.floorPatches }, createRefs(PLAN));
const TABLE = colourTable(PALETTE, PLAN.rooms, { parse: parseColour, mix: mixColour });

// A renderer as the scene leaves it before the first frame: made, given the
// skin, and sized. options are further ones for the renderer.
function setup(options = {}) {
  const gl = createFakeGl();
  const asked = [];
  const refs = createRefs(PLAN);
  const renderer = createGlRenderer({
    gl, plan: PLAN, refs, hooks: {}, parseColour, mixColour, requestFrame: (callback) => asked.push(callback), ...options,
  });
  renderer.setPalette(PALETTE);
  // The frame the skin asked for finds nothing to draw yet.
  for (const callback of asked.splice(0)) callback();
  renderer.resize(1440, 1000, 1);
  const named = (from, ...names) => gl.calls.slice(from).filter((call) => names.includes(call.name));
  const blockPasses = () => renderer.debug.passes.filter((name) => BLOCK_PASSES.includes(name));
  const edgePasses = () => renderer.debug.passes.filter((name) => EDGE_PASSES.includes(name));
  // The last value a uniform was given since a point in the calls.
  const uniform = (from, name) => named(from, 'uniform1f', 'uniform2f', 'uniform3f', 'uniform4f')
    .filter((call) => call.args[0].uniform === name).at(-1)?.args.slice(1);
  // The draw calls of the one frame painted since a point in the calls, each
  // with its pass name and the state it was made under. Everything before is
  // replayed too, so state left by an earlier frame is seen.
  const drawsOf = (from) => {
    const on = new Set();
    const now = {
      offset: null, mask: true, blend: null, depth: null, colour: null, width: null, dash: null, shift: null,
      accentOnly: null, roomTint: null,
    };
    const draws = [];
    gl.calls.forEach(({ name, args }, at) => {
      if (name === 'enable') on.add(args[0]);
      if (name === 'disable') on.delete(args[0]);
      if (name === 'polygonOffset') now.offset = args;
      if (name === 'depthMask') [now.mask] = args;
      if (name === 'blendFunc') now.blend = args;
      if (name === 'depthFunc') [now.depth] = args;
      if (args[0]?.uniform === 'uEdgeColour') now.colour = args.slice(1);
      if (args[0]?.uniform === 'uEdgeWidth') [, now.width] = args;
      if (args[0]?.uniform === 'uDash') [, now.dash] = args;
      if (args[0]?.uniform === 'uScreenOffset') now.shift = args.slice(1);
      if (args[0]?.uniform === 'uAccentOnly') [, now.accentOnly] = args;
      if (args[0]?.uniform === 'uRoomTint') [, now.roomTint] = args;
      if (at >= from && (name === 'drawElements' || name === 'drawArraysInstanced')) draws.push({ name, args, ...now, on: new Set(on) });
    });
    assert.equal(draws.length, renderer.debug.passes.length, 'one pass name per draw call');
    return draws.map((draw, i) => ({ ...draw, pass: renderer.debug.passes[i] }));
  };
  return { gl, refs, renderer, asked, named, blockPasses, edgePasses, uniform, drawsOf, blocks: sceneBlocks() };
}

// The fixture skin's outline colour as the shader is given it.
const EDGE = toRgba(PALETTE.edge, parseColour);

// Outline records of the blocks that are not glazing: three to a side.
const opaqueRecords = (list) => list.filter((block) => block.mat !== 'glass').reduce((n, block) => n + 3 * block.poly.length, 0);
const glazing = (list) => list.filter((block) => block.mat === 'glass');
const BYTES = Uint32Array.BYTES_PER_ELEMENT;

test('the WebGL renderer has every renderer member', () => {
  const { renderer } = setup();
  for (const member of RENDERER_API) assert.ok(member in renderer, member);
  assert.equal(renderer.wallBuildHeight, WALL_BUILD_HEIGHT);
  assert.deepEqual(renderer.pick(10, 10), { itemId: null, deskId: null, roomId: null });
  assert.deepEqual(Object.keys(renderer.debug).sort(),
    ['clientPoint', 'counters', 'coverage', 'heights', 'itemBytes', 'loseContext', 'only', 'palette', 'passes', 'pixel', 'restoreContext', 'setZoom']);
  assert.equal(renderer.debug.only, null);
  assert.equal(renderer.setPalette(PALETTE), undefined);
  for (const set of ['setEditSelection', 'setDeskSelection', 'setRoomSelection', 'setHoverRoom']) {
    assert.equal(renderer[set](null), undefined);
  }
});

test('the first frame sends each mesh and the state texture once', () => {
  const { gl, renderer, blocks, named } = setup();
  const drawn = renderer.draw(frameOf(blocks));
  assert.equal(named(0, 'bufferData').length, 12, 'a vertex, an index and an outline buffer for the ground, walls, leaves and furniture');
  // The colour table went with the skin, before the frame; the state texture goes with the frame.
  assert.equal(named(0, 'texImage2D').length, 2);
  assert.equal(named(0, 'texSubImage2D').length, 0);
  const [colours, state] = named(0, 'texImage2D');
  assert.deepEqual(colours.args.slice(2, 5), [gl.RGBA8, COLOUR_ROW, 1]);
  assert.deepEqual(state.args.slice(2, 5), [gl.R8UI, STATE_WIDTH, 1]);
  assert.deepEqual(renderer.debug.counters, {
    draws: 1, geometryUploads: 4,
    geometryBytes: named(0, 'bufferData').reduce((n, call) => n + call.args[1].byteLength, 0), stateUploads: 1,
    edges: opaqueRecords(blocks.walls.solids) + opaqueRecords(blocks.walls.leaves) + opaqueRecords(blocks.furniture),
  });

  // Glazing is drawn, and counted, in a pass of its own after the rest.
  const opaque = (list) => list.filter((block) => block.mat !== 'glass');
  assert.ok(glazing(blocks.walls.solids).length > 0);
  assert.equal(glazing(blocks.walls.leaves).length + glazing(blocks.furniture).length, 0);
  const draws = named(0, 'drawElements');
  assert.equal(draws.length, 7);
  assert.equal(drawn.prisms, blocks.walls.solids.length + blocks.walls.leaves.length + blocks.furniture.length);
  assert.equal(drawn.faces, draws.reduce((n, call) => n + call.args[1], 0) / 3);
  const sides = (list) => list.reduce((n, block) => n + 9 * block.poly.length - 6, 0);
  const opaqueWalls = sides(opaque(blocks.walls.solids));
  assert.deepEqual(draws.map((call) => call.args), [
    [gl.TRIANGLES, GROUND.voids.count + GROUND.sides.count + GROUND.top.count, gl.UNSIGNED_INT, GROUND.voids.start * BYTES],
    [gl.TRIANGLES, GROUND.rooms.count, gl.UNSIGNED_INT, GROUND.rooms.start * BYTES],
    [gl.TRIANGLES, GROUND.patches.count, gl.UNSIGNED_INT, GROUND.patches.start * BYTES],
    [gl.TRIANGLES, opaqueWalls, gl.UNSIGNED_INT, 0],
    [gl.TRIANGLES, sides(blocks.walls.leaves), gl.UNSIGNED_INT, 0],
    [gl.TRIANGLES, sides(blocks.furniture), gl.UNSIGNED_INT, 0],
    [gl.TRIANGLES, sides(glazing(blocks.walls.solids)), gl.UNSIGNED_INT, opaqueWalls * BYTES],
  ]);

  // Depth comes from the depth buffer, cleared to the far plane each frame
  // and tested from the first block on.
  assert.deepEqual(named(0, 'clearColor')[0].args, [0, 0, 0, 0]);
  assert.deepEqual(named(0, 'clearDepth')[0].args, [1]);
  assert.deepEqual(named(0, 'enable').map((call) => call.args[0]),
    [gl.BLEND, gl.DEPTH_TEST, gl.POLYGON_OFFSET_FILL, gl.BLEND, gl.BLEND, gl.POLYGON_OFFSET_FILL]);
  const depthOn = gl.calls.findIndex((call) => call.name === 'enable' && call.args[0] === gl.DEPTH_TEST);
  assert.ok(depthOn < gl.calls.indexOf(draws[3]) && depthOn > gl.calls.indexOf(draws[2]));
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
  assert.equal(named(from, 'drawElements').length, 35);
  // Each change reached the card as a number.
  for (const uniform of ['uMatrix', 'uToViewer', 'uTurn', 'uWallHeight', 'uBuild']) {
    assert.ok(sent.get(uniform).size > 1, `${uniform} changed`);
  }
  // cutSettings holds the cut height to the wall height, so it moves with either.
  assert.ok(sent.get('uCutHeight').size > 1);
  assert.equal(renderer.debug.counters.geometryUploads, 4);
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
  assert.equal(renderer.debug.counters.geometryUploads, 4);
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
  // Each frame also draws the ground in three calls and the walls' glazing in one.
  assert.equal(named(from, 'drawElements').length, 2 + 2 + 1 + 3 * 4);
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
  assert.equal(named(from, 'drawElements').length, 7);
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
  // An item named as changed is rewritten where it lies: two small
  // uploads, one for its vertices and one for its outline records.
  renderer.furnitureChanged(new Set(['f-1']));
  renderer.draw(frameOf(blocks));
  assert.equal(named(from, 'bufferData').length, 0);
  assert.equal(named(from, 'bufferSubData').length, 2);
  assert.equal(renderer.debug.counters.geometryUploads, 6);

  // Every item may have changed: the whole furniture mesh goes up again.
  renderer.furnitureChanged(undefined);
  renderer.draw(frameOf(blocks));
  assert.equal(named(from, 'bufferData').length, 3);
  assert.equal(renderer.debug.counters.geometryUploads, 7);

  // A floor that has grown past a row of reference numbers is given a
  // taller texture.
  const many = Array.from({ length: STATE_WIDTH }, (_, i) => ({ ...blocks.furniture[0], itemId: `extra-${i}`, itemKey: `extra-${i}` }));
  const before = gl.calls.length;
  renderer.furnitureChanged(undefined);
  renderer.draw(frameOf({ walls: blocks.walls, furniture: many }));
  assert.equal(named(before, 'bufferData').length, 3);
  assert.deepEqual(named(before, 'texImage2D').map((call) => call.args[4]), [2]);
  assert.equal(renderer.debug.counters.edges,
    opaqueRecords(blocks.walls.solids) + opaqueRecords(blocks.walls.leaves) + opaqueRecords(many));
});

// ---- editor moves: only the moved items' bytes go up

// The furniture of a floor with some items' blocks replaced (or, with null,
// removed), as the scene's Map has them after a change: the others keep the
// very same arrays.
function furnitureWith(blocks, replaced) {
  const map = new Map(blocks.furnitureByItem ?? byItem(blocks.furniture));
  for (const [key, list] of Object.entries(replaced)) {
    if (list === null) map.delete(key); else map.set(key, list);
  }
  return { walls: blocks.walls, furniture: [...map.values()].flat(), furnitureByItem: map };
}
const moved = (id, dx) => {
  const item = PLAN.furniture.find((candidate) => candidate.id === id);
  return itemBlocks({ ...item, x: item.x + dx });
};
const groupsOf = (floor) => [...floor.furnitureByItem].map(([key, list]) => ({ key, blocks: list }));
const bytesOf = (buffer) => [...new Uint8Array(buffer)];
// The furniture slot's three buffers as last sent whole: the last three
// bufferData calls of a full upload, which are its vertices, indices and
// outline records.
const furnitureBuffers = (named, from = 0) => {
  const [vertices, indices, records] = named(from, 'bufferData').slice(-3).map((call) => call.args[1]);
  return { vertices, indices, records };
};

test('a moved item rewrites only its own bytes', () => {
  const { gl, refs, renderer, blocks, named } = setup();
  renderer.draw(frameOf(blocks));
  const from = gl.calls.length;
  const before = { ...renderer.debug.counters };

  const next = furnitureWith(blocks, { 'f-2': moved('f-2', 0.5) });
  renderer.furnitureChanged(new Set(['f-2']));
  renderer.draw(frameOf(next));

  // Where the item lies in a full build of the same floor.
  const full = blockMesh(groupsOf(next), refs);
  const fullEdges = edgeRecords(groupsOf(next), refs);
  const { vertexStart, vertexCount } = full.ranges.get('f-2');
  const edge = fullEdges.ranges.get('f-2');
  assert.ok(vertexStart > 0 && vertexCount > 0 && edge.start > 0, 'the item is neither first nor empty');
  const bytes = { vertex: vertexCount * VERTEX_BYTES, edge: edge.count * EDGE_BYTES };
  assert.deepEqual(renderer.debug.itemBytes('f-2'), bytes);
  assert.equal(renderer.debug.itemBytes('nothing'), null);

  assert.deepEqual(named(from, 'bufferData'), []);
  const writes = named(from, 'bufferSubData');
  assert.deepEqual(writes.map((call) => [call.args[1], call.args[2].byteLength]), [
    [vertexStart * VERTEX_BYTES, bytes.vertex],
    [edge.start * EDGE_BYTES, bytes.edge],
  ]);
  // The bytes are the moved item's, as a full build would have them.
  assert.deepEqual(bytesOf(writes[0].args[2]), bytesOf(full.vertices).slice(vertexStart * VERTEX_BYTES, (vertexStart + vertexCount) * VERTEX_BYTES));
  assert.deepEqual(bytesOf(writes[1].args[2]), bytesOf(fullEdges.records).slice(edge.start * EDGE_BYTES, (edge.start + edge.count) * EDGE_BYTES));
  // Each goes into the buffer it belongs to; the index buffer is left alone.
  assert.ok(!named(from, 'bindBuffer').some((call) => call.args[0] === gl.ELEMENT_ARRAY_BUFFER));
  assert.deepEqual(renderer.debug.counters, {
    ...before, draws: before.draws + 1, geometryUploads: before.geometryUploads + 2,
    geometryBytes: before.geometryBytes + bytes.vertex + bytes.edge,
  });
  assert.deepEqual(named(from, 'texImage2D', 'texSubImage2D'), []);

  // Nothing is left to send: the next frame uploads nothing.
  const after = gl.calls.length;
  renderer.draw(frameOf(next));
  assert.deepEqual(named(after, ...UPLOADS), []);

  // Several items in one frame are two writes each, and a key named twice
  // before the frame is written once.
  const again = gl.calls.length;
  const both = furnitureWith(next, { 'f-1': moved('f-1', 0.5), 'f-3': moved('f-3', -0.5) });
  renderer.furnitureChanged(new Set(['f-1']));
  renderer.furnitureChanged(new Set(['f-1', 'f-3']));
  renderer.draw(frameOf(both));
  assert.equal(named(again, 'bufferSubData').length, 4);
  assert.deepEqual(named(again, 'bufferData'), []);
});

test('added, removed and reshaped items rebuild once', () => {
  const reshaped = itemBlocks({ id: 'f-3', type: 'desk', x: 9, y: 2, w: 1.6, d: 0.8 });
  const added = itemBlocks({ id: 'f-9', type: 'desk', x: 4, y: 4, w: 1.6, d: 0.8 });
  assert.notEqual(reshaped.length, sceneBlocks().furniture.filter((block) => block.itemId === 'f-3').length);
  const cases = {
    'a key missing from the items': { named: ['f-2'], change: { 'f-2': null } },
    'a key with no range': { named: ['f-9'], change: { 'f-9': added } },
    'an item whose block count changed': { named: ['f-3'], change: { 'f-3': reshaped } },
    'every item': { named: undefined, change: { 'f-1': moved('f-1', 0.5) } },
    'a changed item among others that only moved': { named: ['f-1', 'f-3'], change: { 'f-1': moved('f-1', 0.5), 'f-3': reshaped } },
  };
  for (const [what, { named: keys, change }] of Object.entries(cases)) {
    const { gl, refs, renderer, blocks, named } = setup();
    renderer.draw(frameOf(blocks));
    const from = gl.calls.length;
    const uploads = renderer.debug.counters.geometryUploads;
    const floor = furnitureWith(blocks, change);
    renderer.furnitureChanged(keys && new Set(keys));
    renderer.draw(frameOf(floor));
    assert.equal(named(from, 'bufferData').length, 3, `${what}: a vertex, an index and an outline buffer`);
    assert.deepEqual(named(from, 'bufferSubData'), [], what);
    assert.equal(renderer.debug.counters.geometryUploads, uploads + 1, what);
    // The buffers are the new floor's, whole.
    const sent = furnitureBuffers(named, from);
    assert.deepEqual(bytesOf(sent.vertices), bytesOf(blockMesh(groupsOf(floor), refs).vertices), what);
    assert.deepEqual(bytesOf(sent.records), bytesOf(edgeRecords(groupsOf(floor), refs).records), what);
    // Once: the same floor again sends nothing.
    const after = gl.calls.length;
    renderer.draw(frameOf(floor));
    assert.deepEqual(named(after, ...UPLOADS), [], what);
  }
});

test('references and selection survive a move and a rebuild', () => {
  const desks = new Map([['desk-0', 'f-1'], ['desk-1', 'f-2']]);
  const { gl, refs, renderer, blocks, named, drawsOf } = setup({ itemOfDesk: (id) => desks.get(id) ?? null });
  renderer.draw(frameOf(blocks));
  renderer.setEditSelection(['f-1', 'f-3']);
  renderer.setDeskSelection('desk-1');
  renderer.draw(frameOf(blocks));
  const numbers = () => ['f-1', 'f-2', 'f-3'].map((key) => refs.item(key));
  const before = numbers();
  assert.equal(new Set(before).size, 3);
  // The state texture's bytes for the three items. Whenever this is read the
  // texture has been sent whole after its last change (checked below), so
  // the array it was sent from is what the card holds.
  const state = () => {
    const bytes = named(0, 'texImage2D').filter((call) => call.args[2] === gl.R8UI).at(-1).args[8];
    return numbers().map((ref) => bytes[ref]);
  };
  const MARKED = [STATE.SELECTED, STATE.DESK_SELECTED, STATE.SELECTED];
  assert.deepEqual(state(), MARKED);

  // A move: the item's vertices still carry its number, and the state
  // texture is not sent again.
  let from = gl.calls.length;
  const next = furnitureWith(blocks, { 'f-1': moved('f-1', 0.5) });
  renderer.furnitureChanged(new Set(['f-1']));
  renderer.draw(frameOf(next));
  const [vertices] = named(from, 'bufferSubData');
  assert.equal(new DataView(vertices.args[2].buffer, vertices.args[2].byteOffset).getUint32(VERTEX_LAYOUT.aRef, true), before[0]);
  assert.deepEqual(named(from, 'texImage2D', 'texSubImage2D'), []);
  assert.deepEqual(numbers(), before);
  assert.deepEqual(state(), MARKED);

  // A rebuild that adds a row's worth of items, so the state texture grows
  // and is sent whole: the numbers and every bit are as they were, and the
  // selected desk's accent outline is still drawn.
  from = gl.calls.length;
  const extra = Object.fromEntries(Array.from({ length: STATE_WIDTH }, (_, i) => [`extra-${i}`,
    itemBlocks({ id: `extra-${i}`, type: 'block', x: 3, y: 3, w: 1, d: 1, h: 1, mat: 'cabinet' })]));
  const grown = furnitureWith(next, extra);
  renderer.furnitureChanged(new Set(Object.keys(extra)));
  renderer.draw(frameOf(grown));
  assert.equal(named(from, 'bufferData').length, 3);
  assert.deepEqual(named(from, 'texImage2D').map((call) => call.args[4]), [2]);
  assert.deepEqual(numbers(), before);
  assert.deepEqual(state(), MARKED);
  assert.ok(drawsOf(from).some((draw) => draw.pass === 'accent-edges'));
});

test('a restored context uploads the moved bytes', () => {
  const { gl, refs, renderer, blocks, named } = setup();
  renderer.draw(frameOf(blocks));
  const first = furnitureBuffers(named);

  const once = furnitureWith(blocks, { 'f-2': moved('f-2', 0.5) });
  renderer.furnitureChanged(new Set(['f-2']));
  renderer.draw(frameOf(once));
  // A move made while the context is gone is kept as well.
  renderer.contextLost();
  const twice = furnitureWith(once, { 'f-1': moved('f-1', -0.5) });
  renderer.furnitureChanged(new Set(['f-1']));
  renderer.draw(frameOf(twice));

  const from = gl.calls.length;
  renderer.contextRestored();
  const sent = furnitureBuffers(named, from);
  assert.deepEqual(bytesOf(sent.vertices), bytesOf(blockMesh(groupsOf(twice), refs).vertices));
  assert.deepEqual(bytesOf(sent.records), bytesOf(edgeRecords(groupsOf(twice), refs).records));
  assert.notDeepEqual(bytesOf(sent.vertices), bytesOf(blockMesh(groupsOf(furnitureWith(blocks, {})), refs).vertices));
  // The very arrays that were written into, not copies, and no partial
  // upload of a move the card has forgotten.
  assert.equal(sent.vertices, first.vertices);
  assert.equal(sent.records, first.records);
  assert.deepEqual(named(from, 'bufferSubData'), []);
  const after = gl.calls.length;
  renderer.draw(frameOf(twice));
  assert.deepEqual(named(after, ...UPLOADS), []);
});

test('items without an id are told apart by their keys', () => {
  const { refs, renderer, named } = setup();
  const blocks = sceneBlocks();
  // As the scene tags the furniture of a plan whose items have no ids: no
  // id on any block, and the item's index as its key.
  const keys = new Map(PLAN.furniture.map((item, index) => [item.id, index]));
  const furniture = blocks.furniture.map((block) => ({ ...block, itemId: undefined, itemKey: keys.get(block.itemId) }));
  renderer.draw(frameOf({ walls: blocks.walls, furniture }));
  // The furniture mesh is the last sent; each vertex carries its item's number.
  const vertices = new DataView(named(0, 'bufferData').at(-3).args[1]);
  const seen = new Set();
  for (let at = 0; at < vertices.byteLength; at += VERTEX_BYTES) seen.add(vertices.getUint32(at + VERTEX_LAYOUT.aRef, true));
  assert.deepEqual([...seen].sort((a, b) => a - b), [0, 1, 2].map((index) => refs.item(index)));
  assert.equal(new Set([0, 1, 2].map((index) => refs.item(index))).size, 3);
  assert.ok(!seen.has(0));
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
  assert.equal(named(from, 'drawElements').length, 7);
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
  const first = { buffers: named(0, 'bufferData'), textures: named(0, 'texImage2D') };
  const programs = named(0, 'createProgram').length;

  renderer.contextLost();
  let from = gl.calls.length;
  assert.deepEqual(renderer.draw(frameOf(blocks, { ...PAGE, cutaway: true, theta: 20 }, cut)), { prisms: 0, faces: 0 });
  renderer.setZoom({ k: 2, x: 0, y: 0 });
  assert.equal(gl.calls.length, from, 'a lost context is not drawn to');

  from = gl.calls.length;
  renderer.contextRestored();
  assert.equal(named(from, 'createProgram').length, programs);
  // The pick target died with the context as well.
  assert.equal(named(from, 'createFramebuffer').length, 1);
  const again = { buffers: named(from, 'bufferData'), textures: named(from, 'texImage2D') };
  assert.equal(again.buffers.length, 12);
  // The very arrays of the first upload, not copies read back from the card.
  again.buffers.forEach((call, i) => assert.equal(call.args[1], first.buffers[i].args[1]));
  // The colour table and the state texture, each made afresh.
  assert.equal(again.textures.length, 2);
  assert.deepEqual(again.textures.map((call) => call.args[2]), [gl.RGBA8, gl.R8UI]);
  again.textures.forEach((call, i) => assert.equal(call.args[8], first.textures[i].args[8]));
  assert.equal(named(from, 'texSubImage2D').length, 0);
  assert.equal(named(from, 'readPixels').length + named(from, 'getBufferSubData').length, 0);
  assert.equal(named(from, 'drawElements').length, 7);
  assert.deepEqual(named(from, 'viewport')[0].args, [0, 0, 1440, 1000]);
  // The handles of the lost context are not used on the new one.
  const arrays = (calls) => calls.map((call) => call.args[0]).filter(Boolean);
  const old = new Set(arrays(gl.calls.slice(0, from).filter((call) => call.name === 'bindVertexArray')));
  // The ground has a face array and three outline arrays (slab, rooms,
  // zones); each block mesh a face array and two outline arrays (opaque,
  // glazing).
  assert.equal(old.size, 4 + 3 * 3);
  for (const array of arrays(named(from, 'bindVertexArray'))) assert.ok(!old.has(array));
  // A new program has forgotten the skin: the tile line's colour is sent
  // again, each outline pass sends its own, and the outlines are drawn.
  const block = [...EDGE.slice(0, 3), PALETTE.edgeOpacity];
  const floorEdge = toRgba(PALETTE.floorEdge, parseColour).slice(0, 3);
  assert.deepEqual(named(from, 'uniform4f').map((call) => [call.args[0].uniform, ...call.args.slice(1)]), [
    ['uTileLine', ...toRgba(PALETTE.tileLine, parseColour)],
    ['uEdgeColour', ...EDGE.slice(0, 3), 0.2],
    ['uEdgeColour', ...floorEdge, 0.18],
    ['uEdgeColour', ...floorEdge, 0.55],
    ['uEdgeColour', ...block], ['uEdgeColour', ...block], ['uEdgeColour', ...block],
    ['uEdgeColour', ...toRgba(PALETTE.glass, parseColour).slice(0, 3), 0.9],
  ]);
  assert.deepEqual(named(from, 'uniform2f').find((call) => call.args[0].uniform === 'uShade').args.slice(1),
    [PALETTE.shadeMin, PALETTE.shadeMax]);
  assert.equal(named(from, 'drawArraysInstanced').length, 7);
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
  assert.equal(named(from, 'deleteBuffer').length, 12);
  assert.equal(named(from, 'deleteVertexArray').length, 4 + 3 * 3);
  assert.equal(named(from, 'deleteTexture').length, 2);
  assert.equal(named(from, 'deleteProgram').length, 3);
  assert.equal(named(from, 'deleteFramebuffer').length, 1);
  assert.equal(named(from, 'deleteRenderbuffer').length, 2);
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
  // The ground is sent first: its face pointers (eight), then its outline's.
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
  // Ten for each outline array: three of the ground's, two of each block mesh's.
  assert.equal(named(0, 'vertexAttribDivisor').length, 90);
  // An array for a part of the records points into the buffer from the
  // part's first record: here the walls' glazing, the seventh array made
  // (after the ground's four and the walls' face and outline arrays).
  const start = opaqueRecords(blocks.walls.solids) * EDGE_BYTES;
  assert.deepEqual(named(0, 'vertexAttribPointer').slice(32, 38).map((call) => call.args[5]),
    [0, 8, 16, 24, 32, 36].map((offset) => start + offset));
  assert.deepEqual(named(0, 'vertexAttribIPointer').slice(24, 28).map((call) => call.args[4]),
    [28, 40, 41, 42].map((offset) => start + offset));
});

test('edges are drawn after offset faces, without depth writes', () => {
  const { gl, renderer, blocks, drawsOf } = setup();
  renderer.draw(frameOf(blocks));
  assert.deepEqual(renderer.debug.passes, [...GROUND_PASSES, ...BLOCK_PASSES, ...EDGE_PASSES, ...GLASS_PASSES]);

  const draws = drawsOf(0);
  const faces = draws.filter((draw) => BLOCK_PASSES.includes(draw.pass));
  const edges = draws.filter((draw) => EDGE_PASSES.includes(draw.pass));
  assert.deepEqual(faces.map((draw) => draw.name), ['drawElements', 'drawElements', 'drawElements']);
  assert.deepEqual(edges.map((draw) => draw.name), ['drawArraysInstanced', 'drawArraysInstanced', 'drawArraysInstanced']);
  for (const face of faces) {
    assert.ok(face.on.has(gl.POLYGON_OFFSET_FILL));
    assert.deepEqual(face.offset, [1, 1]);
    assert.equal(face.mask, true);
    assert.ok(!face.on.has(gl.BLEND));
    assert.ok(face.on.has(gl.DEPTH_TEST));
  }
  const records = [blocks.walls.solids, blocks.walls.leaves, blocks.furniture].map(opaqueRecords);
  // Glazing's records are in the buffer and not in the count.
  assert.ok(blocks.walls.solids.some((block) => block.mat === 'glass'));
  edges.forEach((edge, i) => {
    assert.deepEqual(edge.args, [gl.TRIANGLE_STRIP, 0, 4, records[i]]);
    assert.equal(edge.mask, false);
    assert.ok(edge.on.has(gl.DEPTH_TEST));
    assert.equal(edge.depth, gl.LEQUAL);
    assert.ok(edge.on.has(gl.BLEND));
    assert.deepEqual(edge.blend, [gl.ONE, gl.ONE_MINUS_SRC_ALPHA]);
    // The edges carry no bias of their own.
    assert.ok(!edge.on.has(gl.POLYGON_OFFSET_FILL));
    assert.deepEqual(edge.colour, [...EDGE.slice(0, 3), PALETTE.edgeOpacity]);
    assert.equal(edge.dash, 0);
  });
  assert.equal(renderer.debug.counters.edges, records.reduce((a, b) => a + b));
  assert.deepEqual(gl.calls.filter((call) => call.name === 'depthMask').at(-1).args, [true]);
  const left = new Set();
  for (const { name, args } of gl.calls) {
    if (name === 'enable') left.add(args[0]);
    if (name === 'disable') left.delete(args[0]);
  }
  assert.ok(!left.has(gl.BLEND), 'blending is off again for the next frame\'s faces');
});

test('edge width is in device pixels and ignores zoom', () => {
  const { gl, renderer, blocks, asked, named, uniform, drawsOf } = setup();
  // The widths the three block outline passes of the last frame were drawn at.
  const widths = (from) => drawsOf(from).filter((draw) => EDGE_PASSES.includes(draw.pass)).map((draw) => draw.width);
  renderer.resize(1440, 1000, 2);
  renderer.draw(frameOf(blocks));
  assert.deepEqual(widths(0), [0.6 * 2, 0.6 * 2, 0.6 * 2]);
  assert.deepEqual(uniform(0, 'uViewport'), [2880, 2000]);
  for (const k of [1, 8]) {
    const from = gl.calls.length;
    renderer.setZoom({ k, x: 10, y: 20 });
    asked.pop()();
    // Three outlines of the ground, three of the blocks, one of the glazing.
    assert.equal(named(from, 'drawArraysInstanced').length, 7);
    assert.deepEqual(widths(from), [0.6 * 2, 0.6 * 2, 0.6 * 2], `at a zoom of ${k}`);
  }
  // The width follows the display's density and the skin, nothing else.
  let from = gl.calls.length;
  renderer.resize(1440, 1000, 1);
  assert.deepEqual(widths(from), [0.6, 0.6, 0.6]);
  renderer.setPalette({ ...PALETTE, edgeWidth: 1.1 });
  from = gl.calls.length;
  renderer.draw(frameOf(blocks));
  assert.deepEqual(widths(from), [1.1, 1.1, 1.1]);
});

test('a palette change uploads no geometry', () => {
  const { gl, renderer, blocks, asked, named, drawsOf } = setup();
  // The colour the three block outline passes of the last frame were drawn in.
  const outline = (from) => drawsOf(from).filter((draw) => EDGE_PASSES.includes(draw.pass)).map((draw) => draw.colour);
  renderer.draw(frameOf(blocks));
  const old = [...EDGE.slice(0, 3), PALETTE.edgeOpacity];
  assert.deepEqual(outline(0), [old, old, old]);
  const from = gl.calls.length;
  renderer.setPalette({ ...PALETTE, edge: '#38e1ff', edgeOpacity: 0.85 });
  assert.deepEqual(named(from, 'bufferData', 'bufferSubData'), []);
  assert.equal(asked.length, 1, 'one frame is asked for');
  assert.equal(named(from, 'drawElements').length, 0, 'nothing is drawn until the frame');
  // All a skin change sends at once: the colour table over the texture it
  // has, and the block program's shading range, tile line and hatching.
  assert.deepEqual(gl.calls.slice(from).map((call) => call.name),
    ['activeTexture', 'bindTexture', 'texSubImage2D', 'activeTexture', 'useProgram', 'uniform2f', 'uniform4f', 'uniform1f', 'uniform3f']);
  // They went to the block program, not to whichever was in use.
  const firstFaces = gl.calls.findIndex((call) => call.name === 'drawElements');
  const blockProgram = gl.calls.slice(0, firstFaces).findLast((call) => call.name === 'useProgram').args[0];
  assert.equal(gl.calls[from + 4].args[0], blockProgram);
  assert.deepEqual(gl.calls.slice(from + 5).map((call) => call.args[0].uniform), ['uShade', 'uTileLine', 'uHatch', 'uHatchColour']);

  // The outline's colour is sent with each outline pass of the frame.
  asked[0]();
  const next = [0x38 / 255, 0xe1 / 255, 1, 0.85];
  assert.deepEqual(outline(from), [next, next, next]);
  assert.deepEqual(named(from, 'bufferData', 'bufferSubData'), []);
  assert.equal(named(from, 'drawArraysInstanced').length, 7);
  assert.equal(renderer.debug.counters.geometryUploads, 4);

  // A skin change while the context is lost is kept for the restore.
  renderer.contextLost();
  const lost = gl.calls.length;
  renderer.setPalette({ ...PALETTE, edge: '#ffffff', edgeOpacity: 0.5 });
  assert.equal(gl.calls.length, lost);
  renderer.contextRestored();
  assert.deepEqual(outline(lost), [[1, 1, 1, 0.5], [1, 1, 1, 0.5], [1, 1, 1, 0.5]]);
});

test('the hatch uniform follows the skin', () => {
  const { gl, renderer, blocks, asked, named, uniform } = setup();
  renderer.draw(frameOf(blocks));
  // The fixture's skin does not hatch.
  assert.deepEqual(uniform(0, 'uHatch'), [0]);
  const pencil = [0x11 / 255, 0x22 / 255, 0x33 / 255];
  for (const edgeOpacity of [0.85, 0]) {
    const from = gl.calls.length;
    renderer.setPalette({ ...PALETTE, hatch: true, edge: '#112233', edgeOpacity });
    assert.deepEqual(uniform(from, 'uHatch'), [1]);
    // Three numbers: the outline's opacity is no part of the pencil's colour.
    assert.deepEqual(uniform(from, 'uHatchColour'), pencil, `at outline opacity ${edgeOpacity}`);
    assert.deepEqual(named(from, 'bufferData', 'bufferSubData'), []);
    // Nor does the frame the skin asked for send any geometry.
    for (const callback of asked.splice(0)) callback();
    assert.deepEqual(named(from, 'bufferData', 'bufferSubData'), []);
    assert.ok(named(from, 'drawElements').length > 0);
  }
  assert.equal(renderer.debug.counters.geometryUploads, 4);

  let from = gl.calls.length;
  renderer.setPalette({ ...PALETTE, hatch: false });
  assert.deepEqual(uniform(from, 'uHatch'), [0]);

  // A restored context has forgotten its uniforms and is told the skin again.
  renderer.setPalette({ ...PALETTE, hatch: true, edge: '#112233' });
  renderer.contextLost();
  from = gl.calls.length;
  renderer.contextRestored();
  assert.deepEqual(uniform(from, 'uHatch'), [1]);
  assert.deepEqual(uniform(from, 'uHatchColour'), pencil);
});

test('the hatching is placed in the picture\'s own units and measured in device pixels', () => {
  const { gl, renderer, blocks, asked, named, uniform } = setup();
  renderer.resize(1440, 1000, 2);
  const frame = frameOf(blocks);
  let from = gl.calls.length;
  renderer.draw(frame);
  const placed = () => named(from, 'uniformMatrix4x2fv').map((call) => [call.args[0].uniform, call.args[1], [...call.args[2]]]);
  // Once a frame, however many passes the block program draws, and without
  // the zoom: the hatching must grow with the picture, not slide over it.
  assert.deepEqual(placed(), [['uPicture', false, [...pictureMatrix(frame.view)]]]);
  assert.deepEqual(uniform(from, 'uHatchPixel'), [1 / 2]);
  assert.deepEqual(uniform(from, 'uHatchOnly'), [0]);

  from = gl.calls.length;
  renderer.setZoom({ k: 4, x: 30, y: -20 });
  asked.at(-1)();
  assert.deepEqual(placed(), [['uPicture', false, [...pictureMatrix(frame.view)]]]);
  assert.deepEqual(uniform(from, 'uHatchPixel'), [1 / (4 * 2)]);
});

test('the hatch debug filter draws the blocks alone, as hatching', () => {
  const { gl, renderer, blocks, named, uniform } = setup();
  renderer.setPalette({ ...PALETTE, hatch: true });
  renderer.draw(frameOf(blocks));
  renderer.debug.only = 'hatch';
  let from = gl.calls.length;
  const drawn = renderer.draw(frameOf(blocks));
  // No ground, no outlines, no glazing: only what can carry hatching, with
  // the depth test, so a hatched face behind a block stays hidden.
  assert.deepEqual(renderer.debug.passes, BLOCK_PASSES);
  assert.equal(named(from, 'drawArraysInstanced').length, 0);
  assert.equal(renderer.debug.counters.edges, 0);
  assert.equal(drawn.prisms, blocks.walls.solids.filter((block) => block.mat !== 'glass').length + blocks.walls.leaves.length + blocks.furniture.length);
  assert.deepEqual(uniform(from, 'uHatchOnly'), [1]);
  assert.ok(named(from, 'enable').some((call) => call.args[0] === gl.DEPTH_TEST));
  assert.ok(!named(from, 'disable').some((call) => call.args[0] === gl.DEPTH_TEST));

  // The next ordinary frame is the picture again.
  renderer.debug.only = null;
  from = gl.calls.length;
  renderer.draw(frameOf(blocks));
  assert.deepEqual(uniform(from, 'uHatchOnly'), [0]);
  assert.deepEqual(renderer.debug.passes.filter((name) => EDGE_PASSES.includes(name)), EDGE_PASSES);
});

test('no edge pass at zero opacity', () => {
  const { gl, renderer, blocks, named, edgePasses, drawsOf } = setup();
  renderer.draw(frameOf(blocks));
  assert.deepEqual(edgePasses(), EDGE_PASSES);
  renderer.setPalette({ ...PALETTE, edgeOpacity: 0 });
  const from = gl.calls.length;
  renderer.draw(frameOf(blocks));
  assert.deepEqual(edgePasses(), []);
  // The ground's and the glazing's outlines have strengths of their own and stay.
  assert.deepEqual(renderer.debug.passes, [...GROUND_PASSES, ...BLOCK_PASSES, ...GLASS_PASSES]);
  assert.equal(named(from, 'drawArraysInstanced').length, 4);
  assert.equal(renderer.debug.counters.edges, 0);
  // Nothing is left changed for the faces: no blending, depth writes as they
  // were. Blending is set for the ground before them; depth writes go off and
  // on again for the glazing after them, and at no other time.
  for (const face of drawsOf(from).filter((draw) => BLOCK_PASSES.includes(draw.pass))) {
    assert.ok(!face.on.has(gl.BLEND));
    assert.equal(face.mask, true);
  }
  assert.deepEqual(named(from, 'depthMask', 'blendFunc').map((call) => [call.name, ...call.args]), [
    ['blendFunc', gl.ONE, gl.ONE_MINUS_SRC_ALPHA],
    ['depthMask', false], ['blendFunc', gl.ONE, gl.ONE_MINUS_SRC_ALPHA], ['depthMask', true],
  ]);
  const lastFace = gl.calls.findLastIndex((call) => call.name === 'drawElements' && call.args[3] === 0);
  assert.ok(gl.calls.findIndex((call, at) => at >= from && call.name === 'depthMask') > lastFace);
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
  // Off for the ground, and on from the first block.
  assert.deepEqual(named(from, 'enable').map((call) => call.args[0]),
    [gl.BLEND, gl.DEPTH_TEST, gl.POLYGON_OFFSET_FILL, gl.BLEND, gl.BLEND, gl.POLYGON_OFFSET_FILL]);
  assert.deepEqual(named(from, 'disable').map((call) => call.args[0]),
    [gl.DEPTH_TEST, gl.BLEND, gl.POLYGON_OFFSET_FILL, gl.BLEND, gl.POLYGON_OFFSET_FILL, gl.BLEND]);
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

test('a palette change uploads colours only', () => {
  const { gl, renderer, blocks, asked, named } = setup();
  // The scene's first setPalette, made in the set-up before any frame: the
  // colour table is on the card, so the first picture has its colours.
  assert.equal(named(0, 'texImage2D').length, 1);
  const [first] = named(0, 'texImage2D');
  assert.deepEqual(first.args.slice(0, 8), [gl.TEXTURE_2D, 0, gl.RGBA8, COLOUR_ROW, 1, 0, gl.RGBA, gl.UNSIGNED_BYTE]);
  assert.deepEqual([...first.args[8]], [...TABLE]);
  assert.deepEqual(named(0, 'texSubImage2D', 'bufferData', 'bufferSubData'), []);
  assert.equal(renderer.debug.palette, PALETTE);
  // It is bound to its own unit, and the state texture's unit is active again after.
  const units = named(0, 'activeTexture').map((call) => call.args[0]);
  assert.deepEqual(units, [gl.TEXTURE1, gl.TEXTURE0]);

  renderer.draw(frameOf(blocks));
  const uploads = renderer.debug.counters.geometryUploads;
  let from = gl.calls.length;
  const dark = { ...PALETTE, wall: '#20262c', plinth: '#14181c', glassOpacity: 0.2 };
  renderer.setPalette(dark);
  assert.deepEqual(named(from, ...UPLOADS).map((call) => call.name), ['texSubImage2D']);
  const [second] = named(from, 'texSubImage2D');
  assert.deepEqual(second.args.slice(0, 8), [gl.TEXTURE_2D, 0, 0, 0, COLOUR_ROW, 1, gl.RGBA, gl.UNSIGNED_BYTE]);
  assert.deepEqual([...second.args[8]], [...colourTable(dark, PLAN.rooms, { parse: parseColour, mix: mixColour })]);
  assert.notDeepEqual([...second.args[8]], [...TABLE]);
  assert.equal(renderer.debug.palette, dark);
  // The frame it asked for draws from what is already on the card.
  asked.pop()();
  assert.deepEqual(named(from, ...UPLOADS).map((call) => call.name), ['texSubImage2D']);
  assert.equal(renderer.debug.counters.geometryUploads, uploads);
  assert.equal(named(from, 'drawElements').length, 7);

  // The shading range and the tile line go with the skin.
  from = gl.calls.length;
  renderer.setPalette({ ...PALETTE, shadeMin: 0.15, shadeMax: 0.85, tileLine: '#6c5ce71f' });
  const sent = Object.fromEntries(named(from, 'uniform2f', 'uniform4f').map((call) => [call.args[0].uniform, call.args.slice(1)]));
  assert.deepEqual(sent, { uShade: [0.15, 0.85], uTileLine: toRgba('#6c5ce71f', parseColour) });

  // A palette that lacks a colour is refused whole: nothing is sent and the
  // skin before it stays.
  from = gl.calls.length;
  const kept = renderer.debug.palette;
  assert.throws(() => renderer.setPalette({ ...PALETTE, wood: '' }), { message: 'no colour for wood' });
  assert.equal(gl.calls.length, from);
  assert.equal(renderer.debug.palette, kept);
});

test('a frame before any palette is refused', () => {
  const gl = createFakeGl();
  const renderer = createGlRenderer({ gl, plan: PLAN, refs: createRefs(PLAN), hooks: {}, parseColour, mixColour, requestFrame() {} });
  renderer.resize(1440, 1000, 1);
  assert.throws(() => renderer.draw(frameOf(sceneBlocks())), { message: 'no palette' });
  assert.equal(gl.calls.filter((call) => call.name === 'drawElements').length, 0);
});

test('the ground is drawn first, and the shadow only when it has opacity', () => {
  const { gl, renderer, blocks, named, drawsOf } = setup();
  renderer.setPalette({ ...PALETTE, shadowOpacity: 0.22 });
  let from = gl.calls.length;
  renderer.draw(frameOf(blocks));
  const calls = gl.calls.slice(from);
  const firstDraw = calls.findIndex((call) => call.name === 'drawElements' || call.name === 'drawArraysInstanced');
  const depthOff = calls.findIndex((call) => call.name === 'disable' && call.args[0] === gl.DEPTH_TEST);
  assert.ok(depthOff >= 0 && depthOff < firstDraw);

  const { passes } = renderer.debug;
  assert.deepEqual(passes.slice(0, 16), Array(16).fill('shadow'));
  assert.deepEqual(passes, [...Array(16).fill('shadow'), ...GROUND_PASSES, ...BLOCK_PASSES, ...EDGE_PASSES, ...GLASS_PASSES]);
  assert.ok(passes.indexOf('ground') < passes.indexOf('walls'));
  assert.ok(passes.lastIndexOf('ground-edges') < passes.indexOf('walls') && passes.lastIndexOf('ground') < passes.indexOf('walls'));

  const draws = drawsOf(from);
  const ground = draws.filter((draw) => ['shadow', 'ground', 'ground-edges'].includes(draw.pass));
  assert.equal(ground.length, 16 + GROUND_PASSES.length);
  // Nothing on the ground is tested against depth, so nothing of it is
  // written there either, and each part blends over the last.
  for (const draw of ground) {
    assert.ok(!draw.on.has(gl.DEPTH_TEST), draw.pass);
    assert.ok(draw.on.has(gl.BLEND), draw.pass);
    assert.deepEqual(draw.blend, [gl.ONE, gl.ONE_MINUS_SRC_ALPHA]);
    assert.ok(!draw.on.has(gl.POLYGON_OFFSET_FILL));
  }
  // The blocks are tested, and drawn without blending, as before.
  for (const draw of draws.filter((d) => BLOCK_PASSES.includes(d.pass))) {
    assert.ok(draw.on.has(gl.DEPTH_TEST) && !draw.on.has(gl.BLEND));
    assert.deepEqual(draw.shift, [0, 0]);
  }

  // Each copy of the shadow is the slab's outline, moved to its own place.
  ground.slice(0, 16).forEach((copy, i) => {
    assert.deepEqual(copy.args, [gl.TRIANGLES, GROUND.shadow.count, gl.UNSIGNED_INT, GROUND.shadow.start * BYTES]);
    assert.deepEqual(copy.shift, SHADOW_OFFSETS[i]);
  });
  // Everything after them is where the projection puts it.
  for (const draw of draws.slice(16)) assert.deepEqual(draw.shift, [0, 0], draw.pass);
  // The copies' share of the opacity is in the colour table.
  const table = named(0, 'texSubImage2D').at(-1).args[8];
  assert.equal(table[20 * 4 + 3], Math.round((1 - 0.78 ** (1 / 16)) * 255));

  // In the SVG renderer's paint order: slab, its outline, floors, their
  // outlines, the zones' dashed ones, patches.
  const [slab, slabEdges, floors, roomEdges, zoneEdges, patches] = ground.slice(16);
  assert.deepEqual(slab.args,
    [gl.TRIANGLES, GROUND.voids.count + GROUND.sides.count + GROUND.top.count, gl.UNSIGNED_INT, GROUND.voids.start * BYTES]);
  assert.deepEqual(floors.args, [gl.TRIANGLES, GROUND.rooms.count, gl.UNSIGNED_INT, GROUND.rooms.start * BYTES]);
  assert.deepEqual(patches.args, [gl.TRIANGLES, GROUND.patches.count, gl.UNSIGNED_INT, GROUND.patches.start * BYTES]);
  const floorEdge = toRgba(PALETTE.floorEdge, parseColour).slice(0, 3);
  const outline = ({ args, colour, width, dash }) => ({ records: args[3], colour, width, dash });
  assert.deepEqual(outline(slabEdges), { records: GROUND.edges.slab.count, colour: [...EDGE.slice(0, 3), 0.2], width: 0.6, dash: 0 });
  assert.deepEqual(outline(roomEdges), { records: GROUND.edges.rooms.count, colour: [...floorEdge, 0.18], width: 0.6, dash: 0 });
  assert.deepEqual(outline(zoneEdges), { records: GROUND.edges.zones.count, colour: [...floorEdge, 0.55], width: 1.2, dash: 1 });
  assert.ok(GROUND.edges.rooms.count > 0 && GROUND.edges.zones.count > 0 && GROUND.patches.count > 0);

  // Without opacity there is no shadow to draw, and no call is spent on one.
  renderer.setPalette({ ...PALETTE, shadowOpacity: 0 });
  from = gl.calls.length;
  renderer.draw(frameOf(blocks));
  assert.ok(!renderer.debug.passes.includes('shadow'));
  assert.deepEqual(renderer.debug.passes, [...GROUND_PASSES, ...BLOCK_PASSES, ...EDGE_PASSES, ...GLASS_PASSES]);
  assert.equal(named(from, 'drawElements').length, 7);

  // The ground is not part of the blocks or of the outlines read alone.
  for (const only of ['blocks', 'edges']) {
    renderer.debug.only = only;
    renderer.setPalette({ ...PALETTE, shadowOpacity: 0.22 });
    renderer.draw(frameOf(blocks));
    assert.deepEqual(renderer.debug.passes, only === 'blocks' ? BLOCK_PASSES : EDGE_PASSES);
  }
});

test('glazing follows opaque faces and edges and obeys its toggle', () => {
  const { gl, renderer, blocks, named, drawsOf } = setup();
  const drawn = renderer.draw(frameOf(blocks));
  const { passes } = renderer.debug;
  assert.deepEqual(passes.slice(-2), ['glass', 'glass-edges']);
  const lastOpaque = Math.max(...[...BLOCK_PASSES, ...EDGE_PASSES].map((name) => passes.lastIndexOf(name)));
  assert.ok(lastOpaque >= 0 && passes.indexOf('glass') > lastOpaque && passes.indexOf('glass-edges') > passes.indexOf('glass'));

  const panes = glazing(blocks.walls.solids);
  const opaqueWalls = blocks.walls.solids.filter((block) => block.mat !== 'glass');
  const indices = (list) => list.reduce((n, block) => n + 9 * block.poly.length - 6, 0);
  const records = (list) => list.reduce((n, block) => n + 3 * block.poly.length, 0);
  const [glass, glassEdges] = drawsOf(0).slice(-2);
  // The glazing's part of the walls' index list, after the opaque part.
  assert.deepEqual(glass.args, [gl.TRIANGLES, indices(panes), gl.UNSIGNED_INT, indices(opaqueWalls) * BYTES]);
  assert.deepEqual(glassEdges.args, [gl.TRIANGLE_STRIP, 0, 4, records(panes)]);
  for (const draw of [glass, glassEdges]) {
    assert.equal(draw.mask, false, 'no depth is written');
    assert.ok(draw.on.has(gl.DEPTH_TEST), 'a pane behind a wall is hidden');
    assert.equal(draw.depth, gl.LEQUAL);
    assert.ok(draw.on.has(gl.BLEND));
    assert.deepEqual(draw.blend, [gl.ONE, gl.ONE_MINUS_SRC_ALPHA]);
  }
  assert.ok(glass.on.has(gl.POLYGON_OFFSET_FILL) && !glassEdges.on.has(gl.POLYGON_OFFSET_FILL));
  // The outline is the glazing's own colour, at the skin's width.
  assert.deepEqual(glassEdges.colour, [...toRgba(PALETTE.glass, parseColour).slice(0, 3), 0.9]);
  assert.deepEqual([glassEdges.width, glassEdges.dash], [PALETTE.edgeWidth, 0]);
  assert.deepEqual(gl.calls.filter((call) => call.name === 'depthMask').at(-1).args, [true]);
  assert.equal(drawn.prisms, blocks.walls.solids.length + blocks.walls.leaves.length + blocks.furniture.length);

  // Switched off, glazing is not drawn at all and not counted.
  let from = gl.calls.length;
  const without = renderer.draw(frameOf(blocks, { ...PAGE, glass: false }));
  assert.ok(!renderer.debug.passes.includes('glass') && !renderer.debug.passes.includes('glass-edges'));
  assert.deepEqual(renderer.debug.passes, [...GROUND_PASSES, ...BLOCK_PASSES, ...EDGE_PASSES]);
  assert.equal(without.prisms, drawn.prisms - panes.length);
  assert.equal(without.faces, drawn.faces - indices(panes) / 3);
  assert.deepEqual(named(from, ...UPLOADS), []);

  // The toggles reach glazing as they reach the opaque blocks: a glazed
  // item of furniture goes with the furniture.
  const cabinet = blocks.furniture.filter((block) => block.itemId === 'f-3').map((block) => ({ ...block, mat: 'glass' }));
  const glazed = { walls: blocks.walls, furniture: [...blocks.furniture.filter((block) => block.itemId !== 'f-3'), ...cabinet] };
  // The cabinet changed from opaque to glazing, which no in-place write can do.
  renderer.furnitureChanged(new Set(['f-3']));
  renderer.draw(frameOf(glazed));
  assert.deepEqual(renderer.debug.passes.slice(-4), ['glass', 'glass', 'glass-edges', 'glass-edges']);
  renderer.draw(frameOf(glazed, { ...PAGE, furniture: false }));
  assert.deepEqual(renderer.debug.passes.slice(-3), ['leaf-edges', 'glass', 'glass-edges']);
  // A skin without block outlines still outlines its glazing.
  renderer.setPalette({ ...PALETTE, edgeOpacity: 0 });
  from = gl.calls.length;
  renderer.furnitureChanged(new Set(['f-3']));
  renderer.draw(frameOf(blocks));
  assert.deepEqual(renderer.debug.passes.slice(-2), ['glass', 'glass-edges']);
  assert.equal(drawsOf(from).at(-1).mask, false);
});

test('selection and desk highlights upload the state texture only', () => {
  const desks = new Map([['desk-0', 'f-1'], ['desk-1', 'f-2']]);
  const { gl, refs, renderer, blocks, asked, named, edgePasses, uniform, drawsOf } = setup({ itemOfDesk: (id) => desks.get(id) ?? null });
  // The selected colour's two numbers are the SVG renderer's, given once to
  // the block program when it is made.
  assert.deepEqual(uniform(0, 'uSelected'), [SELECTED_BRIGHTNESS, SELECTED_SATURATION]);
  assert.equal(named(0, 'uniform2f').filter((call) => call.args[0].uniform === 'uSelected').length, 1);

  const many = Array.from({ length: 800 }, (_, i) => ({ ...blocks.furniture[0], itemId: `item-${i}`, itemKey: `item-${i}` }));
  const floor = { walls: blocks.walls, furniture: [...blocks.furniture, ...many] };
  const cutaway = { ...PAGE, cutaway: true };
  renderer.draw(frameOf(floor, cutaway, new Set(['north'])));
  const uploads = renderer.debug.counters.geometryUploads;
  const from = gl.calls.length;
  // The reference numbers whose byte in the last upload has the bit.
  const marked = (bit) => [...named(from, 'texSubImage2D').at(-1).args[8]].flatMap((byte, ref) => (byte & bit ? [ref] : []));
  const numbers = (keys) => keys.map((key) => refs.item(key)).sort((a, b) => a - b);

  const ids = many.map((block) => block.itemKey);
  renderer.setEditSelection(new Set(ids));
  assert.equal(asked.length, 1, 'one frame is asked for');
  assert.equal(gl.calls.length, from, 'nothing is sent until the frame');
  asked[0]();
  assert.deepEqual(marked(STATE.SELECTED), numbers(ids));
  assert.equal(marked(STATE.SELECTED).length, 800);

  renderer.setDeskSelection('desk-0');
  assert.equal(asked.length, 2);
  asked[1]();
  assert.deepEqual(marked(STATE.DESK_SELECTED), [refs.item('f-1')]);

  renderer.setDeskHover('desk-1');
  assert.equal(asked.length, 3);
  asked[2]();
  assert.deepEqual(marked(STATE.DESK_HOVER), [refs.item('f-2')]);

  // Three changes: three small uploads of the one row the floor's numbers
  // fit in, three frames, and no geometry.
  assert.deepEqual(named(from, ...UPLOADS).map((call) => call.name), ['texSubImage2D', 'texSubImage2D', 'texSubImage2D']);
  for (const call of named(from, 'texSubImage2D')) assert.deepEqual(call.args.slice(2, 6), [0, 0, STATE_WIDTH, 1]);
  assert.deepEqual(named(from, 'bufferData', 'bufferSubData'), []);
  assert.equal(asked.length, 3);
  assert.equal(renderer.debug.counters.geometryUploads, uploads);
  // No bit disturbed another: the wall is still cut, the items still selected.
  assert.deepEqual(marked(STATE.CUT), [refs.wall('north')]);
  assert.equal(marked(STATE.SELECTED).length, 800);
  assert.deepEqual(marked(STATE.DESK_SELECTED), [refs.item('f-1')]);

  // The same again changes nothing and asks for nothing.
  renderer.setEditSelection(new Set(ids));
  renderer.setDeskSelection('desk-0');
  renderer.setDeskHover('desk-1');
  assert.equal(asked.length, 3);

  // A selected desk can be hovered as well, and a desk that is selected in
  // the editor keeps that when it stops being the selected desk.
  renderer.setEditSelection(new Set(['f-1', 'f-2']));
  renderer.setDeskSelection('desk-1');
  asked.at(-1)();
  const byte = (key) => named(from, 'texSubImage2D').at(-1).args[8][refs.item(key)];
  assert.equal(byte('f-2'), STATE.SELECTED | STATE.DESK_HOVER | STATE.DESK_SELECTED);
  assert.equal(byte('f-1'), STATE.SELECTED);
  assert.deepEqual(marked(STATE.SELECTED), numbers(['f-1', 'f-2']));
  // A desk that is no item, and an id that is no desk, mark nothing.
  renderer.setDeskSelection('desk-9');
  renderer.setDeskHover(null);
  renderer.setEditSelection(null);
  asked.at(-1)();
  assert.deepEqual([STATE.SELECTED, STATE.DESK_HOVER, STATE.DESK_SELECTED].flatMap(marked), []);
  assert.deepEqual(marked(STATE.CUT), [refs.wall('north')]);
  assert.deepEqual(named(from, 'bufferData', 'bufferSubData'), []);

  // The accent outline is a pass of its own after the furniture's, drawn
  // from the furniture's records in the accent mode.
  renderer.setDeskHover('desk-0');
  let at = gl.calls.length;
  renderer.draw(frameOf(floor));
  assert.deepEqual(renderer.debug.passes, [...GROUND_PASSES, ...BLOCK_PASSES, ...EDGE_PASSES, 'accent-edges', ...GLASS_PASSES]);
  const outlines = drawsOf(at).filter((draw) => draw.name === 'drawArraysInstanced');
  assert.deepEqual(outlines.map((draw) => [draw.pass, draw.accentOnly]), [
    ['ground-edges', 0], ['ground-edges', 0], ['ground-edges', 0],
    ['wall-edges', 0], ['leaf-edges', 0], ['furniture-edges', 0], ['accent-edges', 1], ['glass-edges', 0],
  ]);
  const [furnitureEdges, accentEdges] = outlines.slice(5, 7);
  assert.deepEqual(accentEdges.args, furnitureEdges.args);
  assert.equal(accentEdges.mask, false);
  assert.ok(accentEdges.on.has(gl.DEPTH_TEST) && accentEdges.on.has(gl.BLEND) && !accentEdges.on.has(gl.POLYGON_OFFSET_FILL));
  // Both programs are given the accent colour with the frame.
  const accent = toRgba(PALETTE.accent, parseColour).slice(0, 3);
  assert.deepEqual(named(at, 'uniform3f').map((call) => [call.args[0].uniform, ...call.args.slice(1)]),
    [['uAccent', ...accent], ['uAccent', ...accent]]);

  // A skin without block outlines still outlines a highlighted desk.
  renderer.setPalette({ ...PALETTE, edgeOpacity: 0 });
  at = gl.calls.length;
  renderer.draw(frameOf(floor));
  assert.ok(renderer.debug.passes.includes('accent-edges'));
  assert.deepEqual(edgePasses(), []);
  assert.deepEqual(renderer.debug.passes, [...GROUND_PASSES, ...BLOCK_PASSES, 'accent-edges', ...GLASS_PASSES]);
  const alone = drawsOf(at).find((draw) => draw.pass === 'accent-edges');
  assert.equal(alone.mask, false);
  assert.ok(alone.on.has(gl.DEPTH_TEST) && alone.on.has(gl.BLEND));
  assert.deepEqual(gl.calls.filter((call) => call.name === 'depthMask').at(-1).args, [true]);

  // No desk highlighted, furniture hidden, or a trial reading part of the
  // picture: no accent pass.
  renderer.draw(frameOf(floor, { ...PAGE, furniture: false }));
  assert.ok(!renderer.debug.passes.includes('accent-edges'));
  for (const only of ['blocks', 'edges']) {
    renderer.debug.only = only;
    renderer.draw(frameOf(floor));
    assert.ok(!renderer.debug.passes.includes('accent-edges'), only);
  }
  renderer.debug.only = null;
  renderer.setDeskHover(null);
  renderer.draw(frameOf(floor));
  assert.ok(!renderer.debug.passes.includes('accent-edges'));
});

test('the highlighted room is drawn between the ground and the blocks', () => {
  const { gl, renderer, blocks, asked, named, drawsOf } = setup();
  const frame = frameOf(blocks);
  renderer.draw(frame);
  assert.ok(!renderer.debug.passes.includes('room-tint'));

  const [, hall, commons] = PLAN.rooms;
  renderer.setHoverRoom(hall, frame.view);
  assert.equal(asked.length, 1, 'a new room asks for one frame');
  // The same room again, as the scene sends it on every turn of the view,
  // asks for none; nor does another record of the same room.
  renderer.setHoverRoom(hall, frame.view);
  renderer.setHoverRoom({ ...hall }, frame.view);
  assert.equal(asked.length, 1);

  const from = gl.calls.length;
  asked[0]();
  const { passes } = renderer.debug;
  assert.deepEqual(passes, [...GROUND_PASSES, 'room-tint', ...BLOCK_PASSES, ...EDGE_PASSES, ...GLASS_PASSES]);
  assert.ok(passes.indexOf('room-tint') > passes.lastIndexOf('ground'));
  assert.ok(passes.indexOf('room-tint') > passes.lastIndexOf('ground-edges'));
  assert.ok(passes.indexOf('room-tint') < passes.indexOf('walls'));
  assert.deepEqual(named(from, ...UPLOADS), []);

  // The room's own floor triangles once more, in the accent colour at the
  // tint's strength, blended over the floor with no depth test, and lifted
  // to the height the scene draws the room's outline at.
  const draws = drawsOf(from);
  const tint = draws.find((draw) => draw.pass === 'room-tint');
  const range = GROUND.roomRanges.get(hall.id);
  assert.ok(range.count > 0);
  assert.deepEqual(tint.args, [gl.TRIANGLES, range.count, gl.UNSIGNED_INT, range.start * BYTES]);
  assert.equal(tint.roomTint, 0.22);
  assert.ok(!tint.on.has(gl.DEPTH_TEST) && tint.on.has(gl.BLEND));
  assert.deepEqual(tint.blend, [gl.ONE, gl.ONE_MINUS_SRC_ALPHA]);
  const [x0, y0] = frame.view.project(0, 0, 0);
  const [x1, y1] = frame.view.project(0, 0, 0.01);
  assert.deepEqual(tint.shift, [x1 - x0, y1 - y0]);
  assert.ok(tint.shift[1] < 0, 'up the screen');
  assert.deepEqual(named(from, 'uniform3f')[0].args.slice(1), toRgba(PALETTE.accent, parseColour).slice(0, 3));
  // Nothing after it is tinted or moved.
  for (const draw of draws.filter((d) => d.pass !== 'room-tint')) {
    assert.ok(draw.roomTint === null || draw.roomTint === 0, draw.pass);
    assert.deepEqual(draw.shift, [0, 0], draw.pass);
  }
  assert.equal(drawsOf(from).find((draw) => draw.pass === 'walls').roomTint, 0);

  // Another room is another frame and another range; none clears the tint.
  renderer.setHoverRoom(commons, frame.view);
  assert.equal(asked.length, 2);
  let at = gl.calls.length;
  asked[1]();
  const other = GROUND.roomRanges.get(commons.id);
  assert.deepEqual(drawsOf(at).find((draw) => draw.pass === 'room-tint').args, [gl.TRIANGLES, other.count, gl.UNSIGNED_INT, other.start * BYTES]);
  // A trial reading the blocks or the outlines alone gets no tint.
  for (const only of ['blocks', 'edges']) {
    renderer.debug.only = only;
    renderer.draw(frame);
    assert.ok(!renderer.debug.passes.includes('room-tint'), only);
  }
  renderer.debug.only = null;
  renderer.setHoverRoom(null, frame.view);
  assert.equal(asked.length, 3);
  at = gl.calls.length;
  asked[2]();
  assert.deepEqual(renderer.debug.passes, [...GROUND_PASSES, ...BLOCK_PASSES, ...EDGE_PASSES, ...GLASS_PASSES]);
  assert.deepEqual(named(at, ...UPLOADS), []);
});

test('a pick uses its own target and skips glazing and edges', () => {
  const desks = new Map([['f-1', 'desk-0']]);
  const { gl, refs, renderer, blocks, named } = setup({ deskOfItem: (key) => desks.get(key) });
  // The canvas as the page lays it out, away from the window's corner.
  gl.canvas.getBoundingClientRect = () => ({ left: 10, top: 20, width: 1440, height: 1000 });
  // What the graphics card would answer: the number drawn at the pixel.
  let under = 0;
  gl.readPixels = (...args) => {
    gl.calls.push({ name: 'readPixels', args });
    args[6].set([...encodeRef(under), 255]);
  };
  const nothing = { itemId: null, deskId: null, roomId: null };
  assert.deepEqual(renderer.pick(100, 200), nothing, 'nothing to pick before a frame');
  assert.equal(named(0, 'readPixels').length, 0);
  // The target is made with the programs, before any frame.
  const [made] = named(0, 'bindFramebuffer');
  const target = made.args[1];
  assert.ok(target);

  const frame = frameOf(blocks);
  renderer.draw(frame);
  const { draws } = renderer.debug.counters;
  const passes = [...renderer.debug.passes];
  let from = gl.calls.length;
  under = refs.item('f-1');
  assert.deepEqual(renderer.pick(100, 200), { itemId: 'f-1', deskId: 'desk-0', roomId: null });

  // Its own target, one pixel, read once, and the canvas handed back.
  const calls = gl.calls.slice(from);
  const at = (name, nth = 0) => calls.indexOf(calls.filter((call) => call.name === name)[nth]);
  assert.deepEqual(named(from, 'bindFramebuffer').map((call) => call.args), [[gl.FRAMEBUFFER, target], [gl.FRAMEBUFFER, null]]);
  assert.deepEqual(named(from, 'viewport').map((call) => call.args), [[0, 0, 1, 1], [0, 0, 1440, 1000]]);
  assert.deepEqual(named(from, 'clearColor').map((call) => call.args), [[0, 0, 0, 0]]);
  assert.deepEqual(named(from, 'clearDepth').map((call) => call.args), [[1]]);
  assert.equal(named(from, 'readPixels').length, 1);
  assert.deepEqual(named(from, 'readPixels')[0].args.slice(0, 6), [0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE]);
  assert.ok(at('bindFramebuffer') < at('clear') && at('clear') < at('drawElements'));
  assert.ok(at('drawElements', 3) < at('readPixels') && at('readPixels') < at('bindFramebuffer', 1));

  // The room floors, then the opaque walls, leaves and furniture: no
  // glazing, no slab or patches, no shadow and no outline of any kind.
  const sides = (list) => list.filter((block) => block.mat !== 'glass').reduce((n, block) => n + 9 * block.poly.length - 6, 0);
  assert.deepEqual(named(from, 'drawElements').map((call) => call.args), [
    [gl.TRIANGLES, GROUND.rooms.count, gl.UNSIGNED_INT, GROUND.rooms.start * BYTES],
    [gl.TRIANGLES, sides(blocks.walls.solids), gl.UNSIGNED_INT, 0],
    [gl.TRIANGLES, sides(blocks.walls.leaves), gl.UNSIGNED_INT, 0],
    [gl.TRIANGLES, sides(blocks.furniture), gl.UNSIGNED_INT, 0],
  ]);
  assert.equal(named(from, 'drawArraysInstanced').length, 0);
  // The floors lie under every block and are drawn untested; the blocks
  // are tested against one another. Nothing is blended.
  assert.deepEqual(named(from, 'enable', 'disable').map((call) => [call.name, call.args[0]]),
    [['disable', gl.BLEND], ['disable', gl.DEPTH_TEST], ['enable', gl.DEPTH_TEST]]);
  assert.ok(at('disable', 1) < at('drawElements') && at('drawElements') < at('enable') && at('enable') < at('drawElements', 1));
  assert.deepEqual(named(from, 'depthFunc').map((call) => call.args), [[gl.LEQUAL]]);

  // The pick program, with the frame's own numbers and the frame's matrix
  // narrowed to the pointer's pixel: 90 across and 180 down from the
  // canvas's corner.
  const programs = named(0, 'createProgram').length;
  assert.equal(programs, 3);
  assert.equal(named(from, 'useProgram').length, 1);
  const matrix = named(from, 'uniformMatrix4fv');
  assert.equal(matrix.length, 1);
  const whole = clipMatrix(frame.view, { k: 1, x: 0, y: 0 }, [1440, 1000], depthRangeOf(PLAN));
  assert.deepEqual([...matrix[0].args[2]], [...multiply(pickMatrix(90, 180, 1440, 1000), whole)]);
  const sent = (name) => calls.find((call) => call.args[0]?.uniform === name)?.args.slice(1);
  assert.deepEqual(sent('uToViewer'), frame.view.toViewer.slice(0, 2));
  assert.deepEqual(sent('uWallHeight'), [PAGE.wallHeight]);
  assert.deepEqual(sent('uCutHeight'), [frame.cutHeight]);
  assert.deepEqual(sent('uBuild'), [PAGE.build]);
  assert.deepEqual(sent('uState'), [0]);

  // A pick is not a frame: nothing is uploaded and nothing counted.
  assert.equal(named(from, ...UPLOADS).length, 0);
  assert.equal(renderer.debug.counters.draws, draws);
  assert.deepEqual(renderer.debug.passes, passes);

  // What the number means: an item that is no desk, a room, a wall, nothing.
  under = refs.item('f-3');
  assert.deepEqual(renderer.pick(100, 200), { itemId: 'f-3', deskId: null, roomId: null });
  under = refs.room('hall');
  assert.deepEqual(renderer.pick(100, 200), { itemId: null, deskId: null, roomId: 'hall' });
  under = refs.wall('north');
  assert.ok(under > 0);
  assert.deepEqual(renderer.pick(100, 200), nothing);
  under = 0;
  assert.deepEqual(renderer.pick(100, 200), nothing);

  // A denser display: the pixel is counted in device pixels.
  renderer.resize(1440, 1000, 2);
  from = gl.calls.length;
  renderer.pick(100.4, 200.6);
  assert.deepEqual([...named(from, 'uniformMatrix4fv')[0].args[2]], [...multiply(pickMatrix(180, 361, 2880, 2000), whole)]);
  assert.deepEqual(named(from, 'viewport').at(-1).args, [0, 0, 2880, 2000]);
  renderer.resize(1440, 1000, 1);

  // Outside the canvas nothing is drawn or read.
  from = gl.calls.length;
  under = refs.item('f-1');
  for (const [x, y] of [[9.9, 200], [100, 19.9], [1450, 200], [100, 1020]]) assert.deepEqual(renderer.pick(x, y), nothing);
  assert.equal(gl.calls.length, from);
  assert.deepEqual(renderer.pick(1449.9, 1019.9), { itemId: 'f-1', deskId: 'desk-0', roomId: null });

  // The toggles choose the ranges, as they do in the picture.
  renderer.draw(frameOf(blocks, { ...PAGE, doors: false, furniture: false }));
  from = gl.calls.length;
  renderer.pick(100, 200);
  assert.deepEqual(named(from, 'drawElements').map((call) => call.args[1]), [GROUND.rooms.count, sides(blocks.walls.solids)]);

  // A lost context is not asked anything, and a restored one has a new target.
  renderer.contextLost();
  from = gl.calls.length;
  assert.deepEqual(renderer.pick(100, 200), nothing);
  assert.equal(gl.calls.length, from);
  renderer.contextRestored();
  from = gl.calls.length;
  renderer.pick(100, 200);
  const [again] = named(from, 'bindFramebuffer');
  assert.ok(again.args[1] && again.args[1] !== target);
});

test('a pick before the next frame reads the floor as it now is', () => {
  const { gl, renderer, blocks, named } = setup({ itemOfDesk: () => 'f-1' });
  gl.canvas.getBoundingClientRect = () => ({ left: 0, top: 0, width: 1440, height: 1000 });
  renderer.draw(frameOf(blocks));
  // A highlight marks the state texture stale and waits for its frame; the
  // pick sends it first, and the frame then has nothing left to send.
  renderer.setDeskHover('desk-0');
  let from = gl.calls.length;
  renderer.pick(5, 5);
  assert.equal(named(from, 'texSubImage2D').length, 1);
  assert.ok(gl.calls.indexOf(named(from, 'texSubImage2D')[0]) < gl.calls.indexOf(named(from, 'bindFramebuffer')[0]));
  from = gl.calls.length;
  renderer.pick(5, 5);
  assert.equal(named(from, ...UPLOADS).length, 0);
});

// The fixture's blocks numbered as the scene numbers them: one id a block,
// walls first.
function numbered(blocks) {
  let id = 0;
  const tag = (list) => list.map((block) => ({ ...block, id: id++ }));
  const walls = { solids: tag(blocks.walls.solids), leaves: tag(blocks.walls.leaves) };
  return { walls, furniture: tag(blocks.furniture) };
}

test('the heights a trial reads are the frame\'s: its numbers, its cut walls and its toggles', () => {
  const { renderer, blocks: plain } = setup();
  assert.deepEqual(renderer.debug.heights(), [], 'before the first frame');
  const blocks = numbered(plain);
  const all = [...blocks.walls.solids, ...blocks.walls.leaves, ...blocks.furniture];
  const leafIds = new Set(blocks.walls.leaves.map((block) => block.id));
  const furnitureIds = new Set(blocks.furniture.map((block) => block.id));
  const glassIds = new Set(all.filter((block) => block.mat === 'glass').map((block) => block.id));
  assert.ok(leafIds.size && furnitureIds.size && glassIds.size, 'the fixture has every kind');
  const byId = (rows) => new Map(rows.map((row) => [row[0], row]));

  renderer.draw(frameOf(blocks));
  const whole = renderer.debug.heights();
  // A row for each block the shader draws at a wall height, and no other.
  const drawnAt = (wallHeight) => all.filter((block) => shaderSpan(block, { wallHeight, cut: false, cutHeight: 0, build: 1 }))
    .map((block) => block.id);
  const idsOf = (rows) => rows.map((row) => row[0]).sort((a, b) => a - b);
  assert.deepEqual(idsOf(whole), drawnAt(PAGE.wallHeight));
  assert.equal(whole.length, all.length, 'at full height every block is drawn');
  for (const [id, wallId, z0, z1] of whole) {
    const block = all[id];
    assert.equal(wallId, block.wallId ?? null);
    if (furnitureIds.has(id)) assert.deepEqual([z0, z1], [block.z0, block.z1], 'furniture stands as built');
    else assert.ok(z1 <= PAGE.wallHeight && z1 > z0, 'a wall block stops at the wall height');
  }
  assert.ok(whole.some(([id, , , z1]) => !furnitureIds.has(id) && !leafIds.has(id) && z1 === PAGE.wallHeight), 'a wall reaches the wall height');

  // A lower wall height is a number, not a rebuild: the same blocks, capped.
  renderer.draw(frameOf(blocks, { ...PAGE, wallHeight: 1.2 }));
  const low = renderer.debug.heights();
  assert.deepEqual(idsOf(low), drawnAt(1.2));
  assert.ok(low.length < whole.length, 'blocks that start above the lower wall are gone');
  assert.ok(low.every(([id, , , z1]) => furnitureIds.has(id) || z1 <= 1.2));
  assert.ok(low.some(([id, , , z1]) => leafIds.has(id) && Math.abs(z1 - 0.96 * 1.2) < 1e-12), 'a leaf stops a little short of the wall');

  // Cut walls stop at the cut height; every other block keeps its heights.
  const cutaway = { ...PAGE, cutaway: true, cutHeight: 0.3 };
  renderer.draw(frameOf(blocks, cutaway, new Set(['north'])));
  const cut = byId(renderer.debug.heights());
  let lowered = 0;
  for (const row of whole) {
    const now = cut.get(row[0]);
    if (row[1] !== 'north') assert.deepEqual(now, row);
    else if (now) { assert.ok(now[3] <= 0.3); lowered++; }
    else assert.ok(row[2] >= 0.3, 'only a block that starts at or above the cut is gone');
  }
  assert.ok(lowered > 0);
  renderer.draw(frameOf(blocks, { ...cutaway, cutHeight: 0 }, new Set(['north'])));
  const hidden = renderer.debug.heights();
  assert.ok(hidden.every((row) => row[1] !== 'north'), 'at no height the whole wall is gone');
  assert.equal(hidden.length, whole.filter((row) => row[1] !== 'north').length);
  renderer.draw(frameOf(blocks));
  assert.deepEqual(renderer.debug.heights(), whole, 'and comes back exactly');

  // The toggles and the build decide which groups have rows at all.
  const idsWith = (state) => { renderer.draw(frameOf(blocks, { ...PAGE, ...state })); return new Set(renderer.debug.heights().map((row) => row[0])); };
  const shown = new Set(whole.map((row) => row[0]));
  const without = (hiddenIds) => new Set([...shown].filter((id) => !hiddenIds.has(id)));
  assert.deepEqual(idsWith({ doors: false }), without(leafIds));
  assert.deepEqual(idsWith({ furniture: false }), without(furnitureIds));
  assert.deepEqual(idsWith({ glass: false }), without(glassIds));
  assert.deepEqual(idsWith({ build: 0 }), new Set());
  const half = idsWith({ build: 0.3 });
  assert.ok(half.size > 0 && half.size < shown.size, 'half built, the later blocks have no row yet');

  // Furniture is read from what was last sent to the card.
  const [key, itemBlocksNow] = [...byItem(blocks.furniture)][0];
  const raised = new Map(byItem(blocks.furniture));
  raised.set(key, itemBlocksNow.map((block) => ({ ...block, z1: block.z1 + 1 })));
  const moved = { walls: blocks.walls, furniture: [...raised.values()].flat(), furnitureByItem: raised };
  renderer.draw(frameOf(moved));
  assert.deepEqual(renderer.debug.heights(), whole, 'a new Map nobody announced is not yet drawn');
  renderer.furnitureChanged(new Set([key]));
  renderer.draw(frameOf(moved));
  const after = byId(renderer.debug.heights());
  for (const block of itemBlocksNow) assert.equal(after.get(block.id)[3], block.z1 + 1);
});

// The least of a page mountGlRenderer touches, recording what is attached
// to it and taken back. `observer: false` makes the page refuse the resize
// observer, which is asked for after the canvas has joined the page.
function fakePage({ gl = createFakeGl(), observer = true } = {}) {
  const events = [];
  const canvas = {
    setAttribute() {},
    getContext: (...args) => { events.push(`context ${args[0]}`); return gl; },
    addEventListener: (type) => events.push(`listen ${type}`),
    removeEventListener: (type) => events.push(`unlisten ${type}`),
    remove: () => events.push('canvas removed'),
  };
  const media = {
    addEventListener: () => events.push('watch ratio'),
    removeEventListener: () => events.push('unwatch ratio'),
  };
  const view = {
    devicePixelRatio: 1,
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {},
    matchMedia: () => media,
    ResizeObserver: class {
      constructor() { if (!observer) throw new Error('no resize observer'); }
      observe() { events.push('observe'); }
      disconnect() { events.push('disconnect'); }
    },
  };
  const stage = {
    ownerDocument: { defaultView: view, createElement: () => canvas },
    before: () => events.push('canvas inserted'),
    getBoundingClientRect: () => ({ width: 1440, height: 1000 }),
  };
  return { events, gl, options: { svg: { node: () => stage }, root: { attr() {}, style() {} }, plan: PLAN, hooks: {} } };
}

test('a WebGL renderer that cannot start leaves the page as it was', () => {
  // No context at all: nothing was made.
  const none = fakePage({ gl: null });
  assert.throws(() => mountGlRenderer(none.options), { message: 'WebGL2 is not available' });
  assert.deepEqual(none.events, ['context webgl2']);

  // The shaders do not build: the canvas never joined the page, and the
  // context is given up at once, not left to count against the page's few.
  const real = createFakeGl();
  const unbuilt = new Proxy(real, { get: (target, name) => (name === 'getProgramParameter' ? () => false : target[name]) });
  const broken = fakePage({ gl: unbuilt });
  assert.throws(() => mountGlRenderer(broken.options), /^Error: the block shaders did not build/);
  assert.deepEqual(broken.events, ['context webgl2']);
  assert.equal(real.calls.at(-1).name, 'loseContext');

  // A failure after the canvas joined the page: the canvas is taken out
  // again, what was made on the card is freed and the context given up.
  const late = fakePage({ observer: false });
  assert.throws(() => mountGlRenderer(late.options), { message: 'no resize observer' });
  assert.deepEqual(late.events, ['context webgl2', 'canvas inserted', 'canvas removed']);
  const names = late.gl.calls.map((call) => call.name);
  assert.equal(names.filter((name) => name === 'deleteProgram').length, 3);
  assert.equal(names.at(-1), 'loseContext');
  assert.ok(names.lastIndexOf('deleteProgram') < names.lastIndexOf('loseContext'));
});

test('destroying a mounted WebGL renderer takes back everything it attached', () => {
  const { events, gl, options } = fakePage();
  const renderer = mountGlRenderer(options);
  for (const member of RENDERER_API) assert.ok(member in renderer, member);
  assert.deepEqual(events, [
    'context webgl2', 'canvas inserted', 'observe', 'watch ratio', 'listen webglcontextlost', 'listen webglcontextrestored',
  ]);
  events.length = 0;
  renderer.destroy();
  assert.deepEqual(events, ['unlisten webglcontextlost', 'unlisten webglcontextrestored', 'unwatch ratio', 'disconnect', 'canvas removed']);
  const names = gl.calls.map((call) => call.name);
  assert.equal(names.filter((name) => name === 'deleteProgram').length, 3);
  assert.equal(names.at(-1), 'loseContext');
  // A second call finds nothing left to take back.
  renderer.destroy();
  assert.deepEqual(events.length, 5);
  assert.equal(gl.calls.length, names.length);
});
