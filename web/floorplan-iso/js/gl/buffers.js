// Blocks as bytes a graphics card can draw. Heights, build delay, colour and a
// reference number travel with each vertex so the shader can move or recolour
// it without any of this being rebuilt; nothing here applies wall height,
// cutaway or build growth. No DOM and no d3, so Node tests read the bytes back.

import { HATCHED } from '../frame.js';

// The colour table's fixed order. A colour's index is its position; room
// colours are appended after these.
export const COLOURS = Object.freeze([
  'wall', 'wallCap', 'glass', 'door', 'wood', 'metal', 'fabric', 'fabricB', 'cabinet', 'counter',
  'steel', 'appliance', 'board', 'ceramic', 'pot', 'plant', 'plantLight', 'plinth', 'plinthVoid', 'floorTile',
  'shadow',
]);
const COLOUR_INDEX = new Map(COLOURS.map((name, i) => [name, i]));

// Bit flags. GROUND marks the slab, floors and shadow, whose heights are
// taken as written (no wall height, cut or growth); TILE a floor that carries
// the tile grid, and whose aSpan holds the grid's origin instead of heights.
export const KIND = Object.freeze({ WALL: 1, LEAF: 2, HATCH: 4, GROUND: 8, TILE: 16 });

export const VERTEX_BYTES = 32;
export const EDGE_BYTES = 44;

// Byte offsets of each attribute, for the code that points the shader at them.
export const VERTEX_LAYOUT = Object.freeze({ aPos: 0, aSpan: 8, aDelay: 16, aRef: 20, aNormal: 24, aColour: 28, aTop: 30, aKind: 31 });
export const EDGE_LAYOUT = Object.freeze({
  aA: 0, aB: 8, aSpan: 16, aDelay: 24, aRef: 28, aNormalA: 32, aNormalB: 36, aEnds: 40, aKind: 41, aColour: 42,
});

// aEnds flags of an edge record.
export const ENDS = Object.freeze({ A_TOP: 1, B_TOP: 2, ALWAYS: 4 });

const colourOf = (mat) => {
  const i = COLOUR_INDEX.get(mat);
  // A missing colour must be loud: a silent default would paint the wrong material.
  if (i === undefined) throw new Error(`no colour for material ${mat}`);
  return i;
};

export const int16 = (v) => Math.round(v * 32767);

// Outward plan normal of side i, exactly as projectPrism computes it, so the
// shader's visibility test agrees with the SVG renderer's.
export function sideNormal(poly, i) {
  const [x0, y0] = poly[i];
  const [x1, y1] = poly[(i + 1) % poly.length];
  const len = Math.hypot(x1 - x0, y1 - y0) || 1;
  return [(y1 - y0) / len, -(x1 - x0) / len];
}

// ---------------------------------------------------------------- references

// Walls, then rooms, then furniture items, numbered from 1. Items come last
// and are added on demand so one added in the layout editor never renumbers a
// wall or a room.
export function createRefs(plan) {
  const entries = [];
  const walls = new Map();
  const rooms = new Map();
  const items = new Map();
  const add = (map, type, id) => {
    if (id == null || map.has(id)) return;
    entries.push({ type, id });
    map.set(id, entries.length);
  };
  for (const wall of plan?.walls ?? []) add(walls, 'wall', wall.id);
  for (const room of plan?.rooms ?? []) add(rooms, 'room', room.id);
  return {
    wall: (id) => walls.get(id) ?? 0,
    room: (id) => rooms.get(id) ?? 0,
    item(key) {
      add(items, 'item', key);
      return items.get(key);
    },
    describe: (ref) => entries[ref - 1] ?? null,
    get size() {
      return entries.length;
    },
  };
}

// ---------------------------------------------------------------- vertices

const isGlass = (block) => block.mat === 'glass';

function kindOf(block) {
  return (block.kind === 'wall' ? KIND.WALL : 0) | (block.kind === 'door' ? KIND.LEAF : 0);
}

function refOf(block, key, refs) {
  if (block.wallId !== undefined && block.wallId !== null) return refs.wall(block.wallId);
  return key === null ? 0 : refs.item(key);
}

const vertexCount = (blocks) => blocks.reduce((n, b) => n + 5 * b.poly.length, 0);
const indexCount = (blocks) => blocks.reduce((n, b) => n + 9 * b.poly.length - 6, 0);

// One segment's vertices and its indices, which start at vertexBase because
// the indices address the whole mesh's vertex buffer.
function segmentBytes(blocks, key, refs, vertexBase) {
  const vertices = new ArrayBuffer(vertexCount(blocks) * VERTEX_BYTES);
  const view = new DataView(vertices);
  const indices = new Uint32Array(indexCount(blocks));
  let v = 0;
  let x = 0;
  const put = (block, [px, py], top, [nx, ny], colour, kind, ref) => {
    const o = v * VERTEX_BYTES;
    view.setFloat32(o, px, true);
    view.setFloat32(o + 4, py, true);
    view.setFloat32(o + 8, block.z0, true);
    view.setFloat32(o + 12, block.z1, true);
    view.setFloat32(o + 16, block.delay ?? 0, true);
    view.setUint32(o + 20, ref, true);
    view.setInt16(o + 24, int16(nx), true);
    view.setInt16(o + 26, int16(ny), true);
    view.setUint16(o + 28, colour, true);
    view.setUint8(o + 30, top);
    view.setUint8(o + 31, kind);
    v++;
  };
  for (const block of blocks) {
    const { poly } = block;
    const n = poly.length;
    const colour = colourOf(block.mat);
    const capColour = block.mat === 'wall' ? colourOf('wallCap') : colour;
    const ref = refOf(block, key, refs);
    const kind = kindOf(block);
    const sideKind = kind | (HATCHED.has(block.mat) ? KIND.HATCH : 0);
    for (let i = 0; i < n; i++) {
      const a = poly[i];
      const b = poly[(i + 1) % n];
      const normal = sideNormal(poly, i);
      const s = vertexBase + v;
      put(block, a, 0, normal, colour, sideKind, ref);
      put(block, b, 0, normal, colour, sideKind, ref);
      put(block, b, 1, normal, colour, sideKind, ref);
      put(block, a, 1, normal, colour, sideKind, ref);
      indices.set([s, s + 1, s + 2, s, s + 2, s + 3], x);
      x += 6;
    }
    const topStart = vertexBase + v;
    for (let i = 0; i < n; i++) put(block, poly[i], 1, [0, 0], capColour, kind, ref);
    for (let k = 1; k < n - 1; k++) {
      indices[x++] = topStart;
      indices[x++] = topStart + k;
      indices[x++] = topStart + k + 1;
    }
  }
  return { vertices, indices };
}

// Glass is drawn after everything opaque, so its blocks go last. A furniture
// item is one segment and so cannot straddle the two parts; a wall group can,
// and is split.
function segmentsOf(groups) {
  const segments = [];
  for (const { key, blocks } of groups) {
    if (key === null) {
      segments.push({ key, glass: false, blocks: blocks.filter((b) => !isGlass(b)) });
      segments.push({ key, glass: true, blocks: blocks.filter(isGlass) });
      continue;
    }
    const glass = blocks.some(isGlass);
    if (glass && !blocks.every(isGlass)) throw new Error(`item ${key} mixes glass and opaque blocks`);
    segments.push({ key, glass, blocks });
  }
  return segments;
}

// blockMesh: groups are { key, blocks }, one per furniture item (the item key)
// or a single entry with key null for every wall. Returns the vertex bytes,
// the indices (opaque blocks, then glass), and for each item the ranges its
// bytes occupy, so one item can be rewritten without touching another.
export function blockMesh(groups, refs) {
  const segments = segmentsOf(groups);
  const opaqueIndices = segments.filter((s) => !s.glass).reduce((n, s) => n + indexCount(s.blocks), 0);
  const totalVertices = segments.reduce((n, s) => n + vertexCount(s.blocks), 0);
  const totalIndices = segments.reduce((n, s) => n + indexCount(s.blocks), 0);
  const vertices = new ArrayBuffer(totalVertices * VERTEX_BYTES);
  const bytes = new Uint8Array(vertices);
  const indices = new Uint32Array(totalIndices);
  const ranges = new Map();
  let vCursor = 0;
  let opaqueCursor = 0;
  let glassCursor = opaqueIndices;
  for (const seg of segments) {
    const data = segmentBytes(seg.blocks, seg.key, refs, vCursor);
    bytes.set(new Uint8Array(data.vertices), vCursor * VERTEX_BYTES);
    const indexStart = seg.glass ? glassCursor : opaqueCursor;
    indices.set(data.indices, indexStart);
    if (seg.key !== null) {
      ranges.set(seg.key, {
        vertexStart: vCursor, vertexCount: vertexCount(seg.blocks), indexStart, indexCount: data.indices.length,
      });
    }
    vCursor += vertexCount(seg.blocks);
    if (seg.glass) glassCursor += data.indices.length;
    else opaqueCursor += data.indices.length;
  }
  return {
    vertices,
    indices,
    opaque: { start: 0, count: opaqueIndices },
    glass: { start: opaqueIndices, count: totalIndices - opaqueIndices },
    ranges,
  };
}

// ---------------------------------------------------------------- edges

// Three records a side: the top edge (always drawn), the bottom edge, and the
// vertical edge at each corner, which the shader draws only where the two
// sides it joins differ in facing.
function edgeBytes(blocks, key, refs) {
  const records = new ArrayBuffer(blocks.reduce((n, b) => n + 3 * b.poly.length, 0) * EDGE_BYTES);
  const view = new DataView(records);
  let r = 0;
  const put = (block, a, b, ends, na, nb, colour, kind, ref) => {
    const o = r++ * EDGE_BYTES;
    view.setFloat32(o, a[0], true);
    view.setFloat32(o + 4, a[1], true);
    view.setFloat32(o + 8, b[0], true);
    view.setFloat32(o + 12, b[1], true);
    view.setFloat32(o + 16, block.z0, true);
    view.setFloat32(o + 20, block.z1, true);
    view.setFloat32(o + 24, block.delay ?? 0, true);
    view.setUint32(o + 28, ref, true);
    view.setInt16(o + 32, int16(na[0]), true);
    view.setInt16(o + 34, int16(na[1]), true);
    view.setInt16(o + 36, int16(nb[0]), true);
    view.setInt16(o + 38, int16(nb[1]), true);
    view.setUint8(o + 40, ends);
    view.setUint8(o + 41, kind);
    view.setUint16(o + 42, colour, true);
  };
  for (const block of blocks) {
    const { poly } = block;
    const n = poly.length;
    const colour = colourOf(block.mat);
    const ref = refOf(block, key, refs);
    const kind = kindOf(block) | (HATCHED.has(block.mat) ? KIND.HATCH : 0);
    const normals = poly.map((_, i) => sideNormal(poly, i));
    const all = ENDS.A_TOP | ENDS.B_TOP | ENDS.ALWAYS;
    for (let i = 0; i < n; i++) put(block, poly[i], poly[(i + 1) % n], all, normals[i], normals[i], colour, kind, ref);
    for (let i = 0; i < n; i++) put(block, poly[i], poly[(i + 1) % n], 0, normals[i], normals[i], colour, kind, ref);
    for (let i = 0; i < n; i++) put(block, poly[i], poly[i], ENDS.B_TOP, normals[(i + n - 1) % n], normals[i], colour, kind, ref);
  }
  return records;
}

const recordCount = (blocks) => blocks.reduce((n, b) => n + 3 * b.poly.length, 0);

// edgeRecords: one record per edge, in the same groups as blockMesh, with
// glass blocks' records last.
export function edgeRecords(groups, refs) {
  const segments = segmentsOf(groups);
  const total = segments.reduce((n, s) => n + recordCount(s.blocks), 0);
  const opaque = segments.filter((s) => !s.glass).reduce((n, s) => n + recordCount(s.blocks), 0);
  const records = new ArrayBuffer(total * EDGE_BYTES);
  const bytes = new Uint8Array(records);
  const ranges = new Map();
  let opaqueCursor = 0;
  let glassCursor = opaque;
  for (const seg of segments) {
    const count = recordCount(seg.blocks);
    const start = seg.glass ? glassCursor : opaqueCursor;
    bytes.set(new Uint8Array(edgeBytes(seg.blocks, seg.key, refs)), start * EDGE_BYTES);
    if (seg.key !== null) ranges.set(seg.key, { start, count });
    if (seg.glass) glassCursor += count;
    else opaqueCursor += count;
  }
  return { records, count: total, glass: { start: opaque, count: total - opaque }, ranges };
}

// ---------------------------------------------------------------- one item

// Which part of the index or record list an item belongs to is fixed when the
// mesh is built; an item that has since become glass (or stopped being) must
// move, which an in-place write cannot do.
function partOf(blocks, key) {
  const glass = blocks.some(isGlass);
  if (glass && !blocks.every(isGlass)) throw new Error(`item ${key} mixes glass and opaque blocks`);
  return glass;
}

// writeItem rebuilds one item's vertices and indices and, when their counts
// and part match the item's range, overwrites exactly that range. Otherwise
// nothing changes and the result is null: the caller rebuilds the whole mesh.
export function writeItem(mesh, key, blocks, refs) {
  const range = mesh.ranges.get(key);
  if (!range) return null;
  const glass = partOf(blocks, key);
  if (vertexCount(blocks) !== range.vertexCount || indexCount(blocks) !== range.indexCount) return null;
  if (range.indexCount > 0 && glass !== range.indexStart >= mesh.glass.start) return null;
  const data = segmentBytes(blocks, key, refs, range.vertexStart);
  new Uint8Array(mesh.vertices).set(new Uint8Array(data.vertices), range.vertexStart * VERTEX_BYTES);
  mesh.indices.set(data.indices, range.indexStart);
  return { vertexStart: range.vertexStart, vertexCount: range.vertexCount };
}

// writeItemEdges is writeItem for the outline records.
export function writeItemEdges(edges, key, blocks, refs) {
  const range = edges.ranges.get(key);
  if (!range) return null;
  const glass = partOf(blocks, key);
  if (recordCount(blocks) !== range.count) return null;
  if (range.count > 0 && glass !== range.start >= edges.glass.start) return null;
  new Uint8Array(edges.records).set(new Uint8Array(edgeBytes(blocks, key, refs)), range.start * EDGE_BYTES);
  return { start: range.start, count: range.count };
}
