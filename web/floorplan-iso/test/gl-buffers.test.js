import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  COLOURS, KIND, VERTEX_BYTES, EDGE_BYTES, blockMesh, edgeRecords, createRefs, writeItem, writeItemEdges,
} from '../js/gl/buffers.js';
import { makeView, PRESETS } from '../js/projection.js';
import { PALETTE } from '../js/editor/model.js';
import { prism, rectPoly, ngonPoly, wallPrisms, furniturePrisms, projectPrism } from '../js/geometry.js';

const refs0 = () => createRefs({ walls: [], rooms: [] });
const LE = true;

// Reads one vertex back at the offsets the layout table gives.
function vertex(buffer, i) {
  const v = new DataView(buffer, i * VERTEX_BYTES, VERTEX_BYTES);
  return {
    x: v.getFloat32(0, LE), y: v.getFloat32(4, LE), z0: v.getFloat32(8, LE), z1: v.getFloat32(12, LE),
    delay: v.getFloat32(16, LE), ref: v.getUint32(20, LE), nx: v.getInt16(24, LE) / 32767, ny: v.getInt16(26, LE) / 32767,
    colour: v.getUint16(28, LE), top: v.getUint8(30), kind: v.getUint8(31),
  };
}

function edge(buffer, i) {
  const v = new DataView(buffer, i * EDGE_BYTES, EDGE_BYTES);
  return {
    ax: v.getFloat32(0, LE), ay: v.getFloat32(4, LE), bx: v.getFloat32(8, LE), by: v.getFloat32(12, LE),
    z0: v.getFloat32(16, LE), z1: v.getFloat32(20, LE), delay: v.getFloat32(24, LE), ref: v.getUint32(28, LE),
    nax: v.getInt16(32, LE) / 32767, nay: v.getInt16(34, LE) / 32767, nbx: v.getInt16(36, LE) / 32767, nby: v.getInt16(38, LE) / 32767,
    ends: v.getUint8(40), kind: v.getUint8(41), colour: v.getUint16(42, LE),
  };
}

const near = (a, b, tol = 1 / 32767) => assert.ok(Math.abs(a - b) <= tol, `${a} vs ${b}`);
const box = (props = {}) => prism(rectPoly(2, 3, 1, 0.5), 0.25, 1.25, { delay: 0.5, ...props });

test('a box becomes 20 vertices, 30 indices and 12 edges', () => {
  const refs = refs0();
  const mesh = blockMesh([{ key: 'a', blocks: [box({ mat: 'wood' })] }], refs);
  assert.equal(mesh.vertices.byteLength, 20 * 32);
  assert.equal(mesh.indices.length, 30);
  assert.deepEqual(mesh.opaque, { start: 0, count: 30 });
  assert.deepEqual(mesh.glass, { start: 30, count: 0 });
  assert.deepEqual(mesh.ranges.get('a'), { vertexStart: 0, vertexCount: 20, indexStart: 0, indexCount: 30 });

  const { poly } = box();
  const itemRef = refs.item('a');
  // Side 0: bottom-start, bottom-end, top-end, top-start.
  const side = [0, 1, 2, 3].map((k) => vertex(mesh.vertices, k));
  assert.deepEqual(side.map((s) => s.top), [0, 0, 1, 1]);
  assert.deepEqual(side.map((s) => [s.x, s.y].map((n) => Math.round(n * 1e4) / 1e4)), [poly[0], poly[1], poly[1], poly[0]].map((p) => p.map((n) => Math.round(n * 1e4) / 1e4)));
  for (const s of side) {
    assert.equal(s.z0, 0.25);
    assert.equal(s.z1, 1.25);
    assert.equal(s.delay, 0.5);
    assert.equal(s.ref, itemRef);
    assert.equal(s.colour, COLOURS.indexOf('wood'));
    assert.equal(s.kind, 0);
  }
  // The top follows the 16 side vertices: normal 0, 0, top 1, a fan from vertex 0.
  for (let k = 16; k < 20; k++) {
    const t = vertex(mesh.vertices, k);
    assert.deepEqual([t.nx, t.ny, t.top], [0, 0, 1]);
    assert.deepEqual([t.x, t.y].map((n) => n.toFixed(4)), poly[k - 16].map((n) => n.toFixed(4)));
  }
  assert.deepEqual([...mesh.indices.slice(0, 6)], [0, 1, 2, 0, 2, 3]);
  assert.deepEqual([...mesh.indices.slice(24)], [16, 17, 18, 16, 18, 19]);

  const edges = edgeRecords([{ key: 'a', blocks: [box({ mat: 'wood' })] }], refs);
  assert.equal(edges.count, 12);
  assert.equal(edges.records.byteLength, 12 * 44);
  assert.deepEqual(edges.glass, { start: 12, count: 0 });
  assert.deepEqual(edges.ranges.get('a'), { start: 0, count: 12 });
  const rec = [...Array(12).keys()].map((i) => edge(edges.records, i));
  for (const [i, e] of rec.entries()) {
    assert.deepEqual([e.z0, e.z1, e.delay, e.ref, e.colour], [0.25, 1.25, 0.5, itemRef, COLOURS.indexOf('wood')]);
    if (i < 4) {
      assert.equal(e.ends, 7);
      assert.deepEqual([e.ax, e.ay].map((n) => n.toFixed(4)), poly[i].map((n) => n.toFixed(4)));
      assert.deepEqual([e.bx, e.by].map((n) => n.toFixed(4)), poly[(i + 1) % 4].map((n) => n.toFixed(4)));
      assert.deepEqual([e.nax, e.nay], [e.nbx, e.nby]);
    } else if (i < 8) {
      assert.equal(e.ends, 0);
    } else {
      assert.equal(e.ends, 2);
      assert.deepEqual([e.ax, e.ay], [e.bx, e.by]);
      // Corner i joins side i - 1 and side i.
      const k = i - 8;
      const before = rec[(k + 3) % 4];
      const after = rec[k];
      assert.deepEqual([e.nax, e.nay], [before.nax, before.nay]);
      assert.deepEqual([e.nbx, e.nby], [after.nax, after.nay]);
    }
  }

  // An n-gon has 5n vertices, 9n - 6 indices and 3n edges.
  const gon = blockMesh([{ key: 'g', blocks: [prism(ngonPoly(0, 0, 1, 7), 0, 1, { mat: 'plant' })] }], refs);
  assert.equal(gon.vertices.byteLength / 32, 35);
  assert.equal(gon.indices.length, 57);
  assert.equal(edgeRecords([{ key: 'g', blocks: [prism(ngonPoly(0, 0, 1, 7), 0, 1, { mat: 'plant' })] }], refs).count, 21);
});

test('side normals match projectPrism', () => {
  const view = makeView({ ...PRESETS.iso, cx: 0, cy: 0 });
  const blocks = [
    prism(rectPoly(1, 1, 2, 1, 33), 0, 1, { mat: 'wood' }),
    // Wound clockwise on purpose: prism makes it counter-clockwise first.
    prism([[0, 0], [0, 2], [3, 3], [4, 0]], 0, 1, { mat: 'metal' }),
    prism(ngonPoly(0, 0, 1, 9, 5), 0, 1, { mat: 'plant' }),
  ];
  const mesh = blockMesh([{ key: 'k', blocks }], refs0());
  let base = 0;
  for (const block of blocks) {
    const n = block.poly.length;
    // projectPrism lists only the sides facing the viewer; every one it lists
    // must carry the same normal in the buffer.
    for (const face of projectPrism(block, view).faces) {
      if (face.side === 'top') continue;
      const v = vertex(mesh.vertices, base + 4 * face.side);
      near(v.nx, face.nx);
      near(v.ny, face.ny);
    }
    for (let i = 0; i < n; i++) {
      const [x0, y0] = block.poly[i];
      const [x1, y1] = block.poly[(i + 1) % n];
      const len = Math.hypot(x1 - x0, y1 - y0);
      const v = vertex(mesh.vertices, base + 4 * i);
      near(v.nx, (y1 - y0) / len);
      near(v.ny, -(x1 - x0) / len);
    }
    base += 5 * n;
  }
});

const THICKNESS = { exterior: 0.2, interior: 0.1 };

test('walls, leaves, hatching and glass are flagged and ordered', () => {
  const wall = {
    id: 'w1', kind: 'interior', from: [0, 5], to: [6, 5],
    openings: [
      { a: 1, b: 2, kind: 'door', swing: 'N', hinge: 'a' },
      { a: 3.5, b: 4.5, kind: 'window', sill: 0.9, head: 2.0 },
    ],
  };
  const { solids, leaves } = wallPrisms([wall], 2.7, { thickness: THICKNESS, width: 10, depth: 8 });
  assert.ok(leaves.length === 1 && solids.some((b) => b.mat === 'glass'));
  const walls = [...solids, ...leaves].map((b, i) => ({ ...b, delay: i / 10 }));
  const [slab] = furniturePrisms({ type: 'block', x: 8, y: 6, w: 1, d: 1, h: 1, mat: 'wall' });
  const chair = furniturePrisms({ type: 'block', x: 8, y: 2, w: 1, d: 1, h: 1, mat: 'glass' });
  const refs = createRefs({ walls: [{ id: 'w1' }], rooms: [] });
  const groups = [{ key: null, blocks: walls }, { key: 'slab', blocks: [slab] }, { key: 'pane', blocks: chair }];
  const mesh = blockMesh(groups, refs);

  // Vertices follow the groups in order, with the walls' glass after their opaque blocks.
  const all = [...walls.filter((b) => b.mat !== 'glass'), ...walls.filter((b) => b.mat === 'glass'), slab, ...chair];
  assert.equal(mesh.vertices.byteLength / 32, all.reduce((n, b) => n + 5 * b.poly.length, 0));
  assert.equal(mesh.indices.length, all.reduce((n, b) => n + 9 * b.poly.length - 6, 0));

  // Walk the vertex buffer block by block in the order it was written.
  let at = 0;
  const seen = [];
  for (const block of all) {
    const side = vertex(mesh.vertices, at);
    const top = vertex(mesh.vertices, at + 4 * block.poly.length);
    seen.push({ block, side, top });
    at += 5 * block.poly.length;
  }
  for (const { block, side, top } of seen) {
    if (block === slab) {
      assert.equal(top.colour, COLOURS.indexOf('wallCap'));
      assert.equal(side.kind, KIND.HATCH);
      assert.equal(top.kind & KIND.WALL, 0);
      assert.equal(side.kind & KIND.WALL, 0);
      assert.equal(side.ref, refs.item('slab'));
    } else if (block.kind === 'door') {
      assert.equal(side.kind, KIND.LEAF | KIND.HATCH);
      assert.equal(side.colour, COLOURS.indexOf('door'));
      assert.equal(side.ref, refs.wall('w1'));
    } else if (block.mat === 'wall') {
      assert.equal(side.kind, KIND.WALL | KIND.HATCH);
      assert.equal(top.kind, KIND.WALL);
      assert.equal(top.colour, COLOURS.indexOf('wallCap'));
      assert.equal(side.colour, COLOURS.indexOf('wall'));
      assert.equal(side.ref, refs.wall('w1'));
    } else {
      assert.equal(side.kind, block.kind === 'wall' ? KIND.WALL : 0);
      assert.equal(side.colour, COLOURS.indexOf('glass'));
      assert.equal(top.colour, COLOURS.indexOf('glass'));
    }
  }

  // Glass indices follow every opaque index and address the glass vertices.
  const opaqueIdx = all.filter((b) => b.mat !== 'glass').reduce((n, b) => n + 9 * b.poly.length - 6, 0);
  assert.deepEqual(mesh.opaque, { start: 0, count: opaqueIdx });
  assert.deepEqual(mesh.glass, { start: opaqueIdx, count: mesh.indices.length - opaqueIdx });
  assert.ok(mesh.glass.count > 0);
  const glassColour = COLOURS.indexOf('glass');
  assert.ok([...mesh.indices.slice(0, opaqueIdx)].every((i) => vertex(mesh.vertices, i).colour !== glassColour));
  assert.ok([...mesh.indices.slice(opaqueIdx)].every((i) => vertex(mesh.vertices, i).colour === glassColour));
  assert.equal(mesh.ranges.get('pane').indexStart, opaqueIdx + mesh.glass.count - 30);
  assert.ok(mesh.ranges.get('pane').indexStart >= mesh.glass.start);
  assert.ok(mesh.ranges.get('slab').indexStart < mesh.glass.start);

  // Edge records: the same split, and the block's own flags.
  const edges = edgeRecords(groups, refs);
  const opaqueRecords = [...walls.filter((b) => b.mat !== 'glass'), slab].reduce((n, b) => n + 3 * b.poly.length, 0);
  assert.equal(edges.glass.start, opaqueRecords);
  assert.equal(edges.glass.start + edges.glass.count, edges.count);
  assert.ok(edges.ranges.get('pane').start >= edges.glass.start);
  assert.equal(edge(edges.records, edges.ranges.get('slab').start).kind, KIND.HATCH);
  assert.equal(edge(edges.records, edges.ranges.get('pane').start).colour, COLOURS.indexOf('glass'));
  assert.equal(edge(edges.records, edges.ranges.get('pane').start).kind, 0);
});

test('a balustrade is a wall block with no reference', () => {
  const rail = prism(rectPoly(0, 0, 1, 0.05), 0, 1.1, { kind: 'wall', mat: 'glass', outward: null });
  const mesh = blockMesh([{ key: null, blocks: [rail] }], refs0());
  const v = vertex(mesh.vertices, 0);
  assert.equal(v.ref, 0);
  assert.equal(v.kind, KIND.WALL);
});

test('references name walls, rooms and items and stay stable', () => {
  const refs = createRefs({ walls: [{ id: 'a' }, { id: 'b' }], rooms: [{ id: 'r1' }, { id: 'r2' }] });
  assert.deepEqual([refs.wall('a'), refs.wall('b'), refs.room('r1'), refs.room('r2')], [1, 2, 3, 4]);
  assert.equal(refs.size, 4);
  const desk = refs.item('f-1');
  assert.equal(desk, 5);
  assert.equal(refs.item('f-1'), desk);
  const later = refs.item(7);
  assert.notEqual(later, desk);
  assert.equal(refs.item('f-1'), desk);
  assert.deepEqual([refs.wall('a'), refs.room('r2')], [1, 4]);
  assert.equal(refs.size, 6);
  assert.deepEqual(refs.describe(1), { type: 'wall', id: 'a' });
  assert.deepEqual(refs.describe(4), { type: 'room', id: 'r2' });
  assert.deepEqual(refs.describe(desk), { type: 'item', id: 'f-1' });
  assert.deepEqual(refs.describe(later), { type: 'item', id: 7 });
  assert.equal(refs.describe(0), null);
  assert.equal(refs.describe(99), null);
  // An id that is not in the plan has no number, and a wall id is not a room id.
  assert.equal(refs.wall('nope'), 0);
  assert.equal(refs.room('a'), 0);
  assert.equal(refs.wall('r1'), 0);
});

test('one item is rewritten in place, or not at all', () => {
  const refs = refs0();
  const blocksOf = (x, extra = {}) => [prism(rectPoly(x, 0, 1, 1), 0, 1, { mat: 'wood', delay: 0.1, ...extra })];
  const groups = () => [
    { key: 'a', blocks: blocksOf(0) },
    { key: 'b', blocks: blocksOf(5) },
    { key: 'c', blocks: [...blocksOf(9), prism(ngonPoly(9, 3, 0.5, 6), 0, 1, { mat: 'plant' })] },
    { key: 'g', blocks: [prism(rectPoly(0, 9, 1, 1), 0, 1, { mat: 'glass' })] },
  ];
  const mesh = blockMesh(groups(), refs);
  const edges = edgeRecords(groups(), refs);
  const bytes = (buf) => new Uint8Array(buf.slice(0));

  const vBefore = bytes(mesh.vertices);
  const iBefore = mesh.indices.slice();
  const eBefore = bytes(edges.records);
  const range = mesh.ranges.get('b');
  const eRange = edges.ranges.get('b');

  // Moved and recoloured, same shape: only b's bytes change.
  const moved = blocksOf(6, { mat: 'metal', delay: 0.9 });
  assert.deepEqual(writeItem(mesh, 'b', moved, refs), { vertexStart: range.vertexStart, vertexCount: range.vertexCount });
  assert.deepEqual(writeItemEdges(edges, 'b', moved, refs), eRange);
  const vAfter = bytes(mesh.vertices);
  const lo = range.vertexStart * VERTEX_BYTES;
  const hi = lo + range.vertexCount * VERTEX_BYTES;
  assert.deepEqual(vAfter.slice(0, lo), vBefore.slice(0, lo));
  assert.deepEqual(vAfter.slice(hi), vBefore.slice(hi));
  assert.notDeepEqual(vAfter.slice(lo, hi), vBefore.slice(lo, hi));
  assert.deepEqual([...mesh.indices], [...iBefore]);
  assert.equal(vertex(mesh.vertices, range.vertexStart).x, 5.5);
  assert.equal(vertex(mesh.vertices, range.vertexStart).colour, COLOURS.indexOf('metal'));
  const eAfter = bytes(edges.records);
  const elo = eRange.start * EDGE_BYTES;
  const ehi = elo + eRange.count * EDGE_BYTES;
  assert.deepEqual(eAfter.slice(0, elo), eBefore.slice(0, elo));
  assert.deepEqual(eAfter.slice(ehi), eBefore.slice(ehi));
  assert.notDeepEqual(eAfter.slice(elo, ehi), eBefore.slice(elo, ehi));

  // A different number of blocks or sides, or a move into the other part: nothing changes.
  const v1 = bytes(mesh.vertices);
  const i1 = mesh.indices.slice();
  const e1 = bytes(edges.records);
  const refused = [
    [[...moved, ...blocksOf(7)]],
    [[prism(ngonPoly(5, 0, 1, 5), 0, 1, { mat: 'wood' })]],
    [[]],
    [[prism(rectPoly(5, 0, 1, 1), 0, 1, { mat: 'glass' })]],
  ];
  for (const [blocks] of refused) {
    assert.equal(writeItem(mesh, 'b', blocks, refs), null);
    assert.equal(writeItemEdges(edges, 'b', blocks, refs), null);
  }
  assert.equal(writeItem(mesh, 'unknown', moved, refs), null);
  assert.equal(writeItemEdges(edges, 'unknown', moved, refs), null);
  assert.deepEqual(bytes(mesh.vertices), v1);
  assert.deepEqual([...mesh.indices], [...i1]);
  assert.deepEqual(bytes(edges.records), e1);

  // A later item's indices address its own vertices, so rewriting it keeps them.
  const c = mesh.ranges.get('c');
  assert.ok(writeItem(mesh, 'c', groups()[2].blocks, refs));
  assert.deepEqual([...mesh.indices.slice(c.indexStart, c.indexStart + c.indexCount)].filter((i) => i < c.vertexStart || i >= c.vertexStart + c.vertexCount), []);
});

test('an item that mixes glass and opaque blocks is an error', () => {
  const mixed = [prism(rectPoly(0, 0, 1, 1), 0, 1, { mat: 'glass' }), prism(rectPoly(3, 0, 1, 1), 0, 1, { mat: 'wood' })];
  assert.throws(() => blockMesh([{ key: 'm', blocks: mixed }], refs0()), /item m mixes glass and opaque blocks/);
  assert.throws(() => edgeRecords([{ key: 'm', blocks: mixed }], refs0()), /item m mixes glass and opaque blocks/);
});

test('an unknown material is an error', () => {
  const odd = [prism(rectPoly(0, 0, 1, 1), 0, 1, { mat: 'velvet' })];
  assert.throws(() => blockMesh([{ key: 'v', blocks: odd }], refs0()), /no colour for material velvet/);
  assert.throws(() => edgeRecords([{ key: 'v', blocks: odd }], refs0()), /no colour for material velvet/);
  assert.throws(() => blockMesh([{ key: 'v', blocks: [prism(rectPoly(0, 0, 1, 1), 0, 1, {})] }], refs0()), /no colour for material undefined/);
});

test('every material the furniture builder emits has a colour', () => {
  for (const { type, fields } of PALETTE) {
    const blocks = furniturePrisms({ id: 'p', type, x: 5, y: 3, ...fields });
    assert.doesNotThrow(() => blockMesh([{ key: type, blocks }], refs0()), type);
  }
});
