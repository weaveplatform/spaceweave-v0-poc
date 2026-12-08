// The ground as bytes a graphics card can draw: the slab with its voids, the
// room floors, the tiled patches and the shape the ground shadow is made of.
// It is built once per floor in the blocks' vertex layout, so the block
// programs draw it; nothing here depends on the view or the skin. No DOM and
// no d3, so Node tests read the bytes back.

import { PLINTH } from '../frame.js';
import { isZone } from '../spaces.js';
import { COLOURS, EDGE_BYTES, ENDS, KIND, VERTEX_BYTES, int16, sideNormal } from './buffers.js';
import { triangulate } from './triangulate.js';

// The soft shadow is this many flat copies of the slab's outline, each a
// little see-through and each moved to one of these places, in screen metres.
// The SVG blurs one copy by 0.35 screen metres; a blur there is as costly in
// a zoom as every face together, and copies cost sixteen small draws. Ten
// copies at the blur's radius and six at twice it spread about as far from
// the middle, on average, as that blur does (1.46 against 1.41 radii); an
// even split of eight and eight spread further and looked wider than the SVG.
// The outer ring is turned half a step so no copy lies behind another.
export const SHADOW_SHIFT = Object.freeze([0.3, 0.55]);
const ring = (count, radius, turn) => Array.from({ length: count }, (_, i) => {
  const angle = ((i + turn) / count) * 2 * Math.PI;
  return [SHADOW_SHIFT[0] + radius * Math.cos(angle), SHADOW_SHIFT[1] + radius * Math.sin(angle)];
});
export const SHADOW_OFFSETS = Object.freeze([...ring(10, 0.35, 0), ...ring(6, 0.7, 0.5)]);
export const SHADOW_COPIES = SHADOW_OFFSETS.length;

const colour = (name) => COLOURS.indexOf(name);
const NONE = [0, 0];

// groundMesh: footprint is the slab's polygons, each [outer, ...holes] as
// floorFootprint gives them; rooms and patches are the plan's. The triangles
// are in paint order and each part's range of the index list is returned by
// name, with every room's own range in roomRanges. edges holds the outline
// records, in the blocks' record layout.
export function groundMesh({ footprint, rooms, patches }, refs) {
  const vertices = [];
  const indices = [];
  const vertex = (point, span, top, normal, colourIndex, kind, ref) => {
    vertices.push({ point, span, top, normal, colourIndex, kind, ref });
    return vertices.length - 1;
  };
  // A flat polygon, with its holes if it has any.
  const fill = (rings, span, top, colourIndex, kind = KIND.GROUND, ref = 0) => {
    const { points, triangles } = triangulate(rings);
    const base = vertices.length;
    for (const point of points) vertex(point, span, top, NONE, colourIndex, kind, ref);
    for (const i of triangles) indices.push(base + i);
  };
  const part = (build) => {
    const start = indices.length;
    build();
    return { start, count: indices.length - start };
  };
  // A tiled floor is always at height 0, which frees its span to carry the
  // corner the grid is counted from.
  const floorOf = (area, tiled) => (tiled
    ? { span: [Math.min(...area.polygon.map((p) => p[0])), Math.min(...area.polygon.map((p) => p[1]))], kind: KIND.GROUND | KIND.TILE }
    : { span: [0, 0], kind: KIND.GROUND });

  const down = [-PLINTH, -PLINTH];
  const slab = [-PLINTH, 0];
  const allRings = footprint.flat();

  const shadow = part(() => {
    for (const [outer] of footprint) fill([outer], down, 0, colour('shadow'));
  });
  const voids = part(() => {
    for (const [, ...holes] of footprint) for (const hole of holes) fill([hole], down, 0, colour('plinthVoid'));
  });
  // Holes are wound the other way, so the same rule gives them normals that
  // point into the hole: the sides seen through it are the ones that show.
  const sides = part(() => {
    for (const poly of allRings) {
      for (let i = 0; i < poly.length; i++) {
        const a = poly[i];
        const b = poly[(i + 1) % poly.length];
        const normal = sideNormal(poly, i);
        const s = vertex(a, slab, 0, normal, colour('plinth'), KIND.GROUND, 0);
        vertex(b, slab, 0, normal, colour('plinth'), KIND.GROUND, 0);
        vertex(b, slab, 1, normal, colour('plinth'), KIND.GROUND, 0);
        vertex(a, slab, 1, normal, colour('plinth'), KIND.GROUND, 0);
        indices.push(s, s + 1, s + 2, s, s + 2, s + 3);
      }
    }
  });
  const top = part(() => {
    for (const rings of footprint) fill(rings, slab, 1, colour('plinth'));
  });
  const roomRanges = new Map();
  const roomsPart = part(() => {
    rooms.forEach((room, i) => {
      const { span, kind } = floorOf(room, !isZone(room) && room.floor === 'tile');
      roomRanges.set(room.id, part(() => fill([room.polygon], span, 1, COLOURS.length + i, kind, refs.room(room.id))));
    });
  });
  const patchesPart = part(() => {
    for (const patch of patches) {
      const { span, kind } = floorOf(patch, patch.floor === 'tile');
      fill([patch.polygon], span, 1, colour('floorTile'), kind);
    }
  });

  const bytes = new ArrayBuffer(vertices.length * VERTEX_BYTES);
  const view = new DataView(bytes);
  vertices.forEach((v, i) => {
    const o = i * VERTEX_BYTES;
    view.setFloat32(o, v.point[0], true);
    view.setFloat32(o + 4, v.point[1], true);
    view.setFloat32(o + 8, v.span[0], true);
    view.setFloat32(o + 12, v.span[1], true);
    view.setFloat32(o + 16, 0, true);
    view.setUint32(o + 20, v.ref, true);
    view.setInt16(o + 24, int16(v.normal[0]), true);
    view.setInt16(o + 26, int16(v.normal[1]), true);
    view.setUint16(o + 28, v.colourIndex, true);
    view.setUint8(o + 30, v.top);
    view.setUint8(o + 31, v.kind);
  });

  return {
    vertices: bytes, indices: Uint32Array.from(indices),
    shadow, voids, sides, top, rooms: roomsPart, patches: patchesPart, roomRanges,
    edges: groundEdges(allRings, rooms),
  };
}

// The slab is outlined as a block is (top, bottom and corner edges of every
// ring); a floor's outline is its polygon, flat and always drawn. Rooms and
// zones are apart because a zone's outline is dashed and heavier.
function groundEdges(slabRings, rooms) {
  const records = [];
  const part = (build) => {
    const start = records.length;
    build();
    return { start, count: records.length - start };
  };
  const slab = part(() => {
    const span = [-PLINTH, 0];
    for (const poly of slabRings) {
      const n = poly.length;
      const normals = poly.map((_, i) => sideNormal(poly, i));
      const next = (i) => poly[(i + 1) % n];
      const put = (a, b, ends, na, nb) => records.push({ a, b, span, ends, na, nb, colourIndex: colour('plinth') });
      for (let i = 0; i < n; i++) put(poly[i], next(i), ENDS.A_TOP | ENDS.B_TOP | ENDS.ALWAYS, normals[i], normals[i]);
      for (let i = 0; i < n; i++) put(poly[i], next(i), 0, normals[i], normals[i]);
      for (let i = 0; i < n; i++) put(poly[i], poly[i], ENDS.B_TOP, normals[(i + n - 1) % n], normals[i]);
    }
  });
  const outlines = (zones) => part(() => {
    rooms.forEach((room, i) => {
      if (isZone(room) !== zones) return;
      room.polygon.forEach((a, k) => records.push({
        a, b: room.polygon[(k + 1) % room.polygon.length], span: [0, 0], ends: ENDS.ALWAYS, na: NONE, nb: NONE,
        colourIndex: COLOURS.length + i,
      }));
    });
  });
  const roomsPart = outlines(false);
  const zonesPart = outlines(true);

  const bytes = new ArrayBuffer(records.length * EDGE_BYTES);
  const view = new DataView(bytes);
  records.forEach((r, i) => {
    const o = i * EDGE_BYTES;
    view.setFloat32(o, r.a[0], true);
    view.setFloat32(o + 4, r.a[1], true);
    view.setFloat32(o + 8, r.b[0], true);
    view.setFloat32(o + 12, r.b[1], true);
    view.setFloat32(o + 16, r.span[0], true);
    view.setFloat32(o + 20, r.span[1], true);
    view.setFloat32(o + 24, 0, true);
    view.setUint32(o + 28, 0, true);
    view.setInt16(o + 32, int16(r.na[0]), true);
    view.setInt16(o + 34, int16(r.na[1]), true);
    view.setInt16(o + 36, int16(r.nb[0]), true);
    view.setInt16(o + 38, int16(r.nb[1]), true);
    view.setUint8(o + 40, r.ends);
    view.setUint8(o + 41, KIND.GROUND);
    view.setUint16(o + 42, r.colourIndex, true);
  });
  return { records: bytes, count: records.length, slab, rooms: roomsPart, zones: zonesPart };
}
