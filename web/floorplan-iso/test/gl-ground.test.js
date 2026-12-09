// The ground mesh read back from its bytes: what covers what, in which
// colour, and which outlines go with it.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { PLINTH } from '../js/frame.js';
import { floorFootprint } from '../js/geometry.js';
import { COLOURS, EDGE_BYTES, ENDS, KIND, VERTEX_BYTES, createRefs } from '../js/gl/buffers.js';
import { SHADOW_COPIES, SHADOW_OFFSETS, SHADOW_SHIFT, groundMesh } from '../js/gl/ground.js';

// A 4 m square slab with a 1 m hole, a tiled room, a zone and a tiled patch.
const PLAN = {
  WIDTH: 10, DEPTH: 8, THICKNESS: { exterior: 0.2, interior: 0.1 },
  walls: [{ id: 'w', kind: 'interior', from: [1, 1], to: [5, 4] }],
  FOOTPRINT: [[[[0, 0], [4, 0], [4, 4], [0, 4]], [[1, 1], [2, 1], [2, 2], [1, 2]]]],
  rooms: [
    { id: 'kitchen', name: 'Kitchen', zone: 'service', floor: 'tile', polygon: [[2.5, 0.5], [3.5, 0.5], [3.5, 2], [2.5, 2]] },
    { id: 'desks', name: 'Desks', kind: 'zone', zone: 'work', floor: 'tile', polygon: [[0.5, 2.5], [3.5, 2.5], [3.5, 3.5], [0.5, 3.5]] },
  ],
  floorPatches: [
    { id: 'mat', floor: 'tile', polygon: [[0.25, 0.25], [0.75, 0.25], [0.75, 0.75], [0.25, 0.75]] },
    { id: 'rug', floor: 'wood', polygon: [[0.25, 1], [0.75, 1], [0.75, 1.5], [0.25, 1.5]] },
  ],
};

function build() {
  const refs = createRefs(PLAN);
  const mesh = groundMesh({ footprint: floorFootprint(PLAN), rooms: PLAN.rooms, patches: PLAN.floorPatches }, refs);
  const view = new DataView(mesh.vertices);
  const vertex = (i) => {
    const o = i * VERTEX_BYTES;
    return {
      x: view.getFloat32(o, true), y: view.getFloat32(o + 4, true),
      span: [view.getFloat32(o + 8, true), view.getFloat32(o + 12, true)],
      delay: view.getFloat32(o + 16, true), ref: view.getUint32(o + 20, true),
      normal: [view.getInt16(o + 24, true) / 32767, view.getInt16(o + 26, true) / 32767],
      colour: view.getUint16(o + 28, true), top: view.getUint8(o + 30), kind: view.getUint8(o + 31),
    };
  };
  // The vertices a part's triangles use, three to a triangle.
  const corners = ({ start, count }) => [...mesh.indices.subarray(start, start + count)].map(vertex);
  const area = (part) => {
    const list = corners(part);
    let total = 0;
    for (let i = 0; i < list.length; i += 3) {
      const [a, b, c] = list.slice(i, i + 3);
      total += Math.abs((b.x - a.x) * (c.y - a.y) - (b.y - a.y) * (c.x - a.x)) / 2;
    }
    return total;
  };
  const edges = new DataView(mesh.edges.records);
  const record = (i) => {
    const o = i * EDGE_BYTES;
    const pair = (at) => [edges.getFloat32(o + at, true), edges.getFloat32(o + at + 4, true)];
    const normal = (at) => [edges.getInt16(o + at, true) / 32767, edges.getInt16(o + at + 2, true) / 32767];
    return {
      a: pair(0), b: pair(8), span: pair(16), delay: edges.getFloat32(o + 24, true), ref: edges.getUint32(o + 28, true),
      na: normal(32), nb: normal(36), ends: edges.getUint8(o + 40), kind: edges.getUint8(o + 41),
    };
  };
  const records = ({ start, count }) => Array.from({ length: count }, (_, i) => record(start + i));
  return { refs, mesh, corners, area, records };
}

const near = (a, b) => Math.abs(a - b) < 1e-6;
const height = (v) => (v.top ? v.span[1] : v.span[0]);
const plinth = Math.fround(-PLINTH);

test('the slab keeps its holes and rooms keep their colours', () => {
  const { refs, mesh, corners, area, records } = build();
  assert.ok(mesh.vertices instanceof ArrayBuffer && mesh.indices instanceof Uint32Array);

  // The parts follow one another in paint order and fill the index list.
  const order = ['shadow', 'voids', 'sides', 'top', 'rooms', 'patches'];
  let cursor = 0;
  for (const name of order) {
    assert.equal(mesh[name].start, cursor, name);
    assert.equal(mesh[name].count % 3, 0, name);
    cursor += mesh[name].count;
  }
  assert.equal(cursor, mesh.indices.length);
  for (const v of corners({ start: 0, count: mesh.indices.length })) {
    assert.ok(v.kind & KIND.GROUND);
    assert.equal(v.delay, 0);
  }

  // The top is the square less its hole; the shadow is the whole square and
  // the void floor the hole, both a slab's depth down.
  assert.ok(near(area(mesh.top), 15));
  for (const v of corners(mesh.top)) {
    assert.equal(height(v), 0);
    assert.equal(v.colour, COLOURS.indexOf('plinth'));
    assert.deepEqual(v.normal, [0, 0]);
    assert.ok(!(v.x > 1 && v.x < 2 && v.y > 1 && v.y < 2), 'no corner inside the hole');
  }
  assert.ok(near(area(mesh.shadow), 16));
  for (const v of corners(mesh.shadow)) assert.deepEqual([height(v), v.colour], [plinth, COLOURS.indexOf('shadow')]);
  assert.ok(near(area(mesh.voids), 1));
  for (const v of corners(mesh.voids)) {
    assert.deepEqual([height(v), v.colour], [plinth, COLOURS.indexOf('plinthVoid')]);
    assert.ok(v.x >= 1 && v.x <= 2 && v.y >= 1 && v.y <= 2);
  }

  // A quad for each of the eight ring edges, from the slab's foot to its
  // top. The outer ring's normals point away from the slab and the hole's
  // into the hole: the sides that can be seen.
  assert.equal(mesh.sides.count, 8 * 6);
  const sides = corners(mesh.sides);
  for (let i = 0; i < sides.length; i += 6) {
    const quad = sides.slice(i, i + 6);
    assert.deepEqual([...new Set(quad.map(height))].sort(), [plinth, 0].sort());
    const [nx, ny] = quad[0].normal;
    assert.ok(near(Math.hypot(nx, ny), 1));
    for (const v of quad) {
      assert.deepEqual(v.normal, [nx, ny]);
      assert.equal(v.colour, COLOURS.indexOf('plinth'));
    }
    const mid = [(quad[0].x + quad[1].x) / 2, (quad[0].y + quad[1].y) / 2];
    const onHole = mid[0] >= 1 && mid[0] <= 2 && mid[1] >= 1 && mid[1] <= 2;
    const outward = nx * (mid[0] - (onHole ? 1.5 : 2)) + ny * (mid[1] - (onHole ? 1.5 : 2));
    assert.ok(onHole ? outward < 0 : outward > 0, `side at ${mid}`);
  }

  // Each room is its own range, in its own colour, with its reference.
  assert.deepEqual([...mesh.roomRanges.keys()], ['kitchen', 'desks']);
  let next = mesh.rooms.start;
  PLAN.rooms.forEach((room, i) => {
    const range = mesh.roomRanges.get(room.id);
    assert.equal(range.start, next);
    next += range.count;
    const list = corners(range);
    assert.equal(list.length, 6);
    for (const v of list) {
      assert.equal(v.colour, COLOURS.length + i);
      assert.equal(v.ref, refs.room(room.id));
      assert.equal(v.top, 1);
      assert.ok(room.polygon.some(([x, y]) => near(x, v.x) && near(y, v.y)));
    }
  });
  assert.equal(next, mesh.rooms.start + mesh.rooms.count);
  assert.ok(refs.room('kitchen') > 0 && refs.room('desks') > refs.room('kitchen'));

  // A tiled room carries the grid and its origin; a zone is a tint and has
  // no grid, whatever its floor says.
  for (const v of corners(mesh.roomRanges.get('kitchen'))) {
    assert.equal(v.kind, KIND.GROUND | KIND.TILE);
    assert.deepEqual(v.span, [2.5, 0.5]);
  }
  for (const v of corners(mesh.roomRanges.get('desks'))) {
    assert.equal(v.kind, KIND.GROUND);
    assert.deepEqual(v.span, [0, 0]);
  }
  const patches = corners(mesh.patches);
  assert.equal(patches.length, 12);
  for (const v of patches) assert.deepEqual([v.colour, v.ref, v.top], [COLOURS.indexOf('floorTile'), 0, 1]);
  for (const v of patches.slice(0, 6)) assert.deepEqual([v.kind, ...v.span], [KIND.GROUND | KIND.TILE, 0.25, 0.25]);
  for (const v of patches.slice(6)) assert.deepEqual([v.kind, ...v.span], [KIND.GROUND, 0, 0]);

  // The slab is outlined as a block is: a top, a bottom and a corner record
  // for each of the eight ring edges.
  const { edges } = mesh;
  assert.deepEqual([edges.slab, edges.rooms, edges.zones], [{ start: 0, count: 24 }, { start: 24, count: 4 }, { start: 28, count: 4 }]);
  assert.equal(edges.count, 32);
  assert.equal(edges.records.byteLength, 32 * EDGE_BYTES);
  const slab = records(edges.slab);
  for (const r of slab) assert.deepEqual([r.kind, r.span, r.delay, r.ref], [KIND.GROUND, [plinth, 0], 0, 0]);
  for (const ring of [slab.slice(0, 12), slab.slice(12)]) {
    assert.deepEqual(ring.map((r) => r.ends), [7, 7, 7, 7, 0, 0, 0, 0, 2, 2, 2, 2]);
    for (const r of ring.slice(0, 8)) {
      assert.deepEqual(r.na, r.nb);
      // An edge's normal is square to it.
      assert.ok(near(r.na[0] * (r.b[0] - r.a[0]) + r.na[1] * (r.b[1] - r.a[1]), 0));
    }
    ring.slice(8).forEach((r, i) => {
      assert.deepEqual(r.a, r.b);
      // A corner joins the side before it and the side that starts at it.
      assert.deepEqual([r.na, r.nb], [ring[(i + 3) % 4].na, ring[i].na]);
    });
  }
  // A floor's outline is one flat record per polygon edge, always drawn.
  PLAN.rooms.forEach((room, i) => {
    const outline = records(i === 0 ? edges.rooms : edges.zones);
    outline.forEach((r, k) => {
      assert.equal(r.ends, 4);
      assert.equal(r.ends, ENDS.ALWAYS);
      assert.deepEqual([r.span, r.na, r.nb, r.delay, r.ref, r.kind], [[0, 0], [0, 0], [0, 0], 0, 0, KIND.GROUND]);
      assert.deepEqual([r.a, r.b], [room.polygon[k], room.polygon[(k + 1) % 4]]);
    });
  });
});

test('a floor without voids, rooms or patches is a slab alone', () => {
  const plan = { WIDTH: 6, DEPTH: 4, THICKNESS: { exterior: 0.2 }, walls: [], rooms: [] };
  const mesh = groundMesh({ footprint: floorFootprint(plan), rooms: [], patches: [] }, createRefs(plan));
  assert.deepEqual([mesh.voids.count, mesh.rooms.count, mesh.patches.count], [0, 0, 0]);
  assert.deepEqual([mesh.shadow.count, mesh.sides.count, mesh.top.count], [6, 24, 6]);
  assert.equal(mesh.roomRanges.size, 0);
  assert.deepEqual([mesh.edges.slab.count, mesh.edges.rooms.count, mesh.edges.zones.count], [12, 0, 0]);
});

test('the shadow is sixteen copies spread round its place', () => {
  assert.equal(SHADOW_COPIES, 16);
  assert.equal(SHADOW_OFFSETS.length, 16);
  assert.deepEqual([...SHADOW_SHIFT], [0.3, 0.55]);
  const radii = SHADOW_OFFSETS.map(([x, y]) => Math.hypot(x - 0.3, y - 0.55));
  assert.deepEqual(radii.map((r) => Math.round(r * 100) / 100), [...Array(10).fill(0.35), ...Array(6).fill(0.7)]);
  // The copies balance, so the shadow as a whole lies where the SVG's does.
  const mean = (axis) => SHADOW_OFFSETS.reduce((n, offset) => n + offset[axis], 0) / 16;
  assert.ok(near(mean(0), 0.3) && near(mean(1), 0.55));
  assert.equal(new Set(SHADOW_OFFSETS.map((offset) => offset.map((v) => v.toFixed(6)).join())).size, 16);
});
