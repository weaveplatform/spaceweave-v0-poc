// Turns plan data into vertical prisms (a convex footprint extruded from z0 to
// z1), and prisms into screen faces drawn back to front.
//
// SVG has no depth buffer, so draw order is everything. Sorting prisms by a
// single depth number fails whenever a long wall sits next to a small chair: the
// wall's centre can be nearer than the chair while its far end is behind it.
// Instead we order each pair whose screen boxes overlap by a separating axis of
// their footprints, then topologically sort. That is exact for disjoint convex
// prisms standing on the floor, which is nearly everything here.

const DEG = Math.PI / 180;

export const DOOR_HEAD = 2.1;
export const LEAF_HEIGHT = 2.05;
export const LEAF_THICKNESS = 0.04;

// ---------------------------------------------------------------- polygons

export function signedArea(poly) {
  let a = 0;
  for (let i = 0; i < poly.length; i++) {
    const [x0, y0] = poly[i];
    const [x1, y1] = poly[(i + 1) % poly.length];
    a += x0 * y1 - x1 * y0;
  }
  return a / 2;
}

export function polygonArea(poly) {
  return Math.abs(signedArea(poly));
}

// Positive signed area, so the outward normal of edge p→q is (dy, −dx).
export function ensurePositive(poly) {
  return signedArea(poly) < 0 ? [...poly].reverse() : poly;
}

export function pointInPolygon([x, y], poly) {
  let inside = false;
  for (let i = 0, j = poly.length - 1; i < poly.length; j = i++) {
    const [xi, yi] = poly[i];
    const [xj, yj] = poly[j];
    if (yi > y !== yj > y && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) inside = !inside;
  }
  return inside;
}

// The area two polygons share (either winding, even-odd fill). Both are cut
// into horizontal slabs at every vertex height; inside a slab no edge starts
// or ends, so each polygon is a row of trapezoids and the overlap's width is
// piecewise linear in y, integrated exactly. That keeps rooms which only
// share a wall line at an overlap of 0 (± rounding), where a point-sampled or
// area-sum test can't tell touching from overlapping. internal/floorplans/processing/floorgraph's
// overlapArea is the same algorithm in Go; keep them in step.
export function overlapArea(a, b) {
  const box = (p) => {
    let [x0, y0, x1, y1] = [Infinity, Infinity, -Infinity, -Infinity];
    for (const [x, y] of p) {
      x0 = Math.min(x0, x); x1 = Math.max(x1, x);
      y0 = Math.min(y0, y); y1 = Math.max(y1, y);
    }
    return [x0, y0, x1, y1];
  };
  const [ax0, ay0, ax1, ay1] = box(a);
  const [bx0, by0, bx1, by1] = box(b);
  const lo = Math.max(ay0, by0);
  const hi = Math.min(ay1, by1);
  if (!(lo < hi && Math.max(ax0, bx0) < Math.min(ax1, bx1))) return 0;
  const ys = [...new Set([...a, ...b].map((p) => p[1]).filter((y) => y > lo && y < hi))].sort((p, q) => p - q);
  const cuts = [lo, ...ys, hi];
  // Each crossing edge's x at the slab's bottom and top, sorted by x at its
  // middle; consecutive pairs bound the polygon's trapezoids.
  const traps = (p, y0, y1) => {
    const ym = (y0 + y1) / 2;
    const xs = [];
    for (let i = 0, j = p.length - 1; i < p.length; j = i++) {
      const [px, py] = p[j];
      const [qx, qy] = p[i];
      if (py > ym !== qy > ym) {
        const at = (y) => px + ((y - py) * (qx - px)) / (qy - py);
        xs.push([at(ym), at(y0), at(y1)]);
      }
    }
    xs.sort((u, v) => u[0] - v[0]);
    const out = [];
    for (let k = 0; k + 1 < xs.length; k += 2) out.push([xs[k][1], xs[k + 1][1], xs[k][2], xs[k + 1][2]]);
    return out;
  };
  let area = 0;
  for (let s = 0; s + 1 < cuts.length; s++) {
    const [y0, y1] = [cuts[s], cuts[s + 1]];
    if (!(y1 > y0)) continue;
    const ta = traps(a, y0, y1);
    if (!ta.length) continue;
    const tb = traps(b, y0, y1);
    for (const u of ta) for (const v of tb) area += (y1 - y0) * sharedWidth(u, v);
  }
  return area;
}

// The integral over t in [0, 1] of the width two trapezoids share, each
// given as [left, right] x at t = 0 then at t = 1. The width is linear
// between the points where any two of the four edges cross, so it is exact
// to sample it there and add up trapezoids.
function sharedWidth([al0, ar0, al1, ar1], [bl0, br0, bl1, br1]) {
  const edges = [[al0, al1], [ar0, ar1], [bl0, bl1], [br0, br1]];
  const ts = [0, 1];
  for (let i = 0; i < 4; i++) {
    for (let j = i + 1; j < 4; j++) {
      const d0 = edges[i][0] - edges[j][0];
      const d1 = edges[i][1] - edges[j][1];
      if (d0 !== d1) {
        const t = d0 / (d0 - d1);
        if (t > 0 && t < 1) ts.push(t);
      }
    }
  }
  ts.sort((p, q) => p - q);
  const w = (t) => {
    const l = Math.max(al0 + (al1 - al0) * t, bl0 + (bl1 - bl0) * t);
    const r = Math.min(ar0 + (ar1 - ar0) * t, br0 + (br1 - br0) * t);
    return Math.max(0, r - l);
  };
  let s = 0;
  for (let k = 0; k + 1 < ts.length; k++) s += ((w(ts[k]) + w(ts[k + 1])) / 2) * (ts[k + 1] - ts[k]);
  return s;
}

// Grows a simple polygon by d along its edge normals (mitred corners), for
// the slab under the outer face of the exterior walls.
export function offsetPolygon(poly, d) {
  const p = ensurePositive(poly);
  const n = p.length;
  const normal = (a, b) => {
    const len = Math.hypot(b[0] - a[0], b[1] - a[1]) || 1;
    return [(b[1] - a[1]) / len, -(b[0] - a[0]) / len];
  };
  return p.map((v, i) => {
    const n0 = normal(p[(i - 1 + n) % n], v);
    const n1 = normal(v, p[(i + 1) % n]);
    const bx = n0[0] + n1[0];
    const by = n0[1] + n1[1];
    const k = d / Math.max(0.2, (bx * n1[0] + by * n1[1]));
    return [v[0] + bx * k, v[1] + by * k];
  });
}

// A generated footprint is already offset to the wall faces. Older plans
// retain their outline/bounding-box slab and explicit voids.
export function floorFootprint(plan) {
  const polygons = plan.FOOTPRINT?.length ? plan.FOOTPRINT : [[
    offsetPolygon(plan.OUTLINE ?? [[0, 0], [plan.WIDTH, 0], [plan.WIDTH, plan.DEPTH], [0, plan.DEPTH]], plan.THICKNESS.exterior / 2),
    ...(plan.VOIDS ?? []),
  ]];
  return polygons.map(([outer, ...holes]) => [ensurePositive(outer), ...holes.map((h) => [...ensurePositive(h)].reverse())]);
}

export function pointInFootprint(point, polygons) {
  return polygons.some(([outer, ...holes]) => pointInPolygon(point, outer) && !holes.some((h) => pointInPolygon(point, h)));
}

// Outer and inner vertical faces have opposite winding. Compound top
// rings let SVG cut holes without a zero-width bridge or a filled recess.
export function projectFootprint(polygons, view, z0, z1) {
  const out = [];
  polygons.forEach((rings, i) => {
    rings.forEach((ring, j) => {
      const faces = projectPrism({ poly: ring }, view, z0, z1).faces;
      for (const f of faces) {
        if (f.side !== 'top') out.push({ ...f, id: `${i}/${j}/${f.side}` });
      }
    });
    out.push({ id: `${i}/top`, side: 'top', rings: rings.map((r) => r.map(([x, y]) => view.project(x, y, z1))) });
  });
  return out;
}

export function centroid(poly) {
  let x = 0;
  let y = 0;
  for (const p of poly) {
    x += p[0];
    y += p[1];
  }
  return [x / poly.length, y / poly.length];
}

// w runs along the rotated x axis, d along the rotated y axis.
export function rectPoly(cx, cy, w, d, rotDeg = 0) {
  const c = Math.cos(rotDeg * DEG);
  const s = Math.sin(rotDeg * DEG);
  const hw = w / 2;
  const hd = d / 2;
  return [[-hw, -hd], [hw, -hd], [hw, hd], [-hw, hd]].map(([u, v]) => [cx + u * c - v * s, cy + u * s + v * c]);
}

// Convex, so it still works with the separating-axis ordering. Each corner is
// cut into `segments` straight pieces. The default single chamfer reads as soft
// at plan scale; true arcs multiply the faces drawn (and the frame time) for
// slivers a few pixels wide.
export function roundedRectPoly(cx, cy, w, d, rotDeg = 0, r = 0, segments = 1) {
  if (r <= 1e-6) return rectPoly(cx, cy, w, d, rotDeg);
  const c = Math.cos(rotDeg * DEG);
  const s = Math.sin(rotDeg * DEG);
  const hw = w / 2 - r;
  const hd = d / 2 - r;
  const corners = [[hw, hd, 0], [-hw, hd, 90], [-hw, -hd, 180], [hw, -hd, 270]];
  const out = [];
  for (const [u0, v0, a0] of corners) {
    for (let i = 0; i <= segments; i++) {
      const a = (a0 + (90 * i) / segments) * DEG;
      const u = u0 + r * Math.cos(a);
      const v = v0 + r * Math.sin(a);
      out.push([cx + u * c - v * s, cy + u * s + v * c]);
    }
  }
  return out;
}

export function ngonPoly(cx, cy, r, n = 12, rotDeg = 0) {
  const out = [];
  for (let i = 0; i < n; i++) {
    const a = rotDeg * DEG + (i / n) * 2 * Math.PI;
    out.push([cx + r * Math.cos(a), cy + r * Math.sin(a)]);
  }
  return out;
}

// The separating-axis sort tests every edge of both footprints against every
// vertex, so a 24-sided tub against a 16-sided seat costs ~40× a box pair.
// Ordering only needs the rough shape: sort on at most 8 evenly spaced
// vertices (inscribed, still convex) and draw the full outline.
const SORT_VERTICES = 8;

export function simplify(poly, max = SORT_VERTICES) {
  if (poly.length <= max) return poly;
  return Array.from({ length: max }, (_, i) => poly[Math.floor((i * poly.length) / max)]);
}

export function prism(poly, z0, z1, props = {}) {
  const p = ensurePositive(poly);
  return { poly: p, sortPoly: simplify(p), z0, z1, ...props };
}

// ---------------------------------------------------------------- walls

const COMPASS = { N: [0, -1], S: [0, 1], E: [1, 0], W: [-1, 0] };

function wallFrame(wall, thickness) {
  const [ax, ay] = wall.from;
  const [bx, by] = wall.to;
  const len = Math.hypot(bx - ax, by - ay);
  const ux = (bx - ax) / len;
  const uy = (by - ay) / len;
  // A per-wall thickness covers columns and shaft walls, which are modelled
  // as short walls so they follow the wall-height slider.
  const t = wall.thickness ?? thickness[wall.kind];
  // A footprint along the wall from offset s0 to s1, tt thick, centred on the line.
  const band = (s0, s1, tt = t) => {
    const nx = -uy * (tt / 2);
    const ny = ux * (tt / 2);
    const p0 = [ax + ux * s0, ay + uy * s0];
    const p1 = [ax + ux * s1, ay + uy * s1];
    return [[p0[0] + nx, p0[1] + ny], [p1[0] + nx, p1[1] + ny], [p1[0] - nx, p1[1] - ny], [p0[0] - nx, p0[1] - ny]];
  };
  // Opening coordinates are absolute along the wall's axis.
  const offsetOf = (coord) => (Math.abs(ux) > Math.abs(uy) ? (coord - ax) / ux : (coord - ay) / uy);
  return { ax, ay, ux, uy, len, t, band, offsetOf };
}

// Solid intervals of [lo, hi] once the openings are removed.
export function solidRuns(lo, hi, holes) {
  const sorted = [...holes].sort((p, q) => p[0] - q[0]);
  const runs = [];
  let cursor = lo;
  for (const [h0, h1] of sorted) {
    if (h0 > cursor) runs.push([cursor, h0]);
    cursor = Math.max(cursor, h1);
  }
  if (hi > cursor) runs.push([cursor, hi]);
  return runs;
}

export function splitRun([s0, s1], maxPiece) {
  const n = Math.max(1, Math.ceil((s1 - s0) / maxPiece - 1e-9));
  const step = (s1 - s0) / n;
  return Array.from({ length: n }, (_, i) => [s0 + i * step, s0 + (i + 1) * step]);
}

function doorLeaves(wall, frame, s0, s1, opening, H) {
  // In a cutaway the leaves would otherwise stand taller than the walls around them.
  const leafHeight = Math.min(LEAF_HEIGHT, H * 0.96);
  const [cx, cy] = COMPASS[opening.swing];
  // Compass identifies the side of the wall. The leaf itself follows the
  // wall's normal; a global compass vector shears leaves on angled walls.
  const normal = [-frame.uy, frame.ux];
  const side = normal[0] * cx + normal[1] * cy < 0 ? -1 : 1;
  const [sx, sy] = normal.map((v) => v * side);
  const half = frame.t / 2;
  const leaf = (hingeS, width, along) => {
    // The leaf stands open at 90°, its edge against the hinge jamb, on the swing side.
    const inset = (LEAF_THICKNESS / 2 + 0.01) * along;
    const hx = frame.ax + frame.ux * (hingeS + inset) + sx * half;
    const hy = frame.ay + frame.uy * (hingeS + inset) + sy * half;
    const poly = [
      [hx - frame.ux * (LEAF_THICKNESS / 2), hy - frame.uy * (LEAF_THICKNESS / 2)],
      [hx + frame.ux * (LEAF_THICKNESS / 2), hy + frame.uy * (LEAF_THICKNESS / 2)],
      [hx + frame.ux * (LEAF_THICKNESS / 2) + sx * width, hy + frame.uy * (LEAF_THICKNESS / 2) + sy * width],
      [hx - frame.ux * (LEAF_THICKNESS / 2) + sx * width, hy - frame.uy * (LEAF_THICKNESS / 2) + sy * width],
    ];
    return prism(poly, 0, leafHeight, { kind: 'door', mat: 'door', wallId: wall.id });
  };
  const width = s1 - s0;
  if (opening.kind === 'double-door') return [leaf(s0, width / 2, 1), leaf(s1, width / 2, -1)];
  // a/b refer to increasing absolute coordinates, whereas s0/s1 follow
  // the wall's own direction, which may run backwards along that axis.
  const forward = (Math.abs(frame.ux) > Math.abs(frame.uy) ? frame.ux : frame.uy) > 0;
  return (opening.hinge !== 'b') === forward ? [leaf(s0, width, 1)] : [leaf(s1, width, -1)];
}

// Every wall, carved at its openings, as prisms up to wall height H.
// Door leaves are returned separately so they can be toggled.
export function wallPrisms(walls, H, { thickness, width, depth, outline = null, footprint = null, maxPiece = Infinity }) {
  const solids = [];
  const leaves = [];
  const centre = [width / 2, depth / 2];
  // Which side of an exterior wall is outside. For a rectangle the side away
  // from the centre; for an L-shape or slanted facade, probe just past the wall
  // and ask the outline.
  const isOutside = (px, py, nx, ny) => {
    const probe = [px + nx * 0.5, py + ny * 0.5];
    if (footprint?.length) return !pointInFootprint(probe, footprint);
    return outline ? !pointInPolygon(probe, outline) : nx * (px - centre[0]) + ny * (py - centre[1]) > 0;
  };

  for (const wall of walls) {
    const f = wallFrame(wall, thickness);
    const ext = wall.ext ?? f.t / 2;
    const mat = wall.kind === 'glass' ? 'glass' : 'wall';
    let outward = null;
    if (wall.kind === 'exterior') {
      const mid = [f.ax + (f.ux * f.len) / 2, f.ay + (f.uy * f.len) / 2];
      let [nx, ny] = [-f.uy, f.ux];
      if (!isOutside(mid[0], mid[1], nx, ny)) [nx, ny] = [-nx, -ny];
      outward = [nx, ny];
    }
    const base = { wallId: wall.id, outward, kind: 'wall' };

    const openings = (wall.openings ?? []).map((o) => {
      const a = f.offsetOf(o.a);
      const b = f.offsetOf(o.b);
      return { ...o, s0: Math.min(a, b), s1: Math.max(a, b) };
    });

    for (const run of solidRuns(-ext, f.len + ext, openings.map((o) => [o.s0, o.s1]))) {
      for (const [s0, s1] of splitRun(run, maxPiece)) {
        solids.push(prism(f.band(s0, s1), 0, H, { ...base, mat }));
      }
    }

    for (const o of openings) {
      if (o.kind === 'window') {
        const sill = Math.min(o.sill, H);
        const head = Math.min(o.head, H);
        if (sill > 0) solids.push(prism(f.band(o.s0, o.s1), 0, sill, { ...base, mat: 'wall' }));
        if (head > sill) solids.push(prism(f.band(o.s0, o.s1, f.t * 0.35), sill, head, { ...base, mat: 'glass' }));
        if (H > o.head) solids.push(prism(f.band(o.s0, o.s1), o.head, H, { ...base, mat: 'wall' }));
      } else {
        if (H > DOOR_HEAD) solids.push(prism(f.band(o.s0, o.s1), DOOR_HEAD, H, { ...base, mat: 'wall' }));
        if (o.kind !== 'opening') leaves.push(...doorLeaves(wall, f, o.s0, o.s1, o, H));
      }
    }
  }
  return { solids, leaves };
}

// A glass balustrade round the edge of each void (plan.VOIDS), one thin prism
// per edge: a hole in the floor is guarded, not walled in, so it stays open
// to look into whatever the wall-height slider says.
export const BALUSTRADE = { height: 1.1, thickness: 0.05 };

export function balustradePrisms(voids, H) {
  const top = Math.min(BALUSTRADE.height, H);
  const out = [];
  for (const v of voids ?? []) {
    const key = (p, q) => `${p[0]},${p[1]};${q[0]},${q[1]}`;
    const edges = new Set(v.map((p, i) => key(p, v[(i + 1) % v.length])));
    for (let i = 0; i < v.length; i++) {
      const [a, b] = [v[i], v[(i + 1) % v.length]];
      // A void round a core is one ring that reaches the core by a slit, in
      // along an edge and back out along the same edge reversed. The slit
      // has no width and nothing along it to guard.
      if (edges.has(key(b, a))) continue;
      const f = wallFrame({ from: a, to: b, kind: 'glass', thickness: BALUSTRADE.thickness }, {});
      if (!(f.len > 0.05)) continue;
      out.push(prism(f.band(0, f.len), 0, top, { kind: 'wall', mat: 'glass', outward: null }));
    }
  }
  return out;
}

// ---------------------------------------------------------------- furniture

const DESK_HEIGHT = 0.75;
const TABLE_HEIGHT = 0.74;

// withItemIds gives every furniture item without an id the one the server
// gives the same item, f-<n> in plan order (plan.ItemID in Go). Plans traced
// before items had ids, and the built-in examples, then name their items the
// way a layout edit expects. The plan is returned with a new furniture array;
// items that already have an id keep it.
export function withItemIds(plan) {
  if (!Array.isArray(plan.furniture) || plan.furniture.every((item) => item.id)) return plan;
  return { ...plan, furniture: plan.furniture.map((item, i) => (item.id ? item : { ...item, id: `f-${i + 1}` })) };
}

// How the furniture is shaped, as opposed to coloured. Skins set this: corner
// rounds the soft rectangles (seats, desk tops), facets multiplies the sides of
// round things. The defaults give the original blocky model.
export const BLOCKY = { corner: 0, facets: 1 };

export function furniturePrisms(item, style = BLOCKY) {
  const { x, y } = item;
  const n = (sides) => Math.round(sides * style.facets);
  // A rectangle with corners rounded by up to style.corner, never more than a
  // quarter of its shorter side so thin parts stay rectangles.
  const soft = (cx, cy, w, d, rot = 0) => roundedRectPoly(cx, cy, w, d, rot, Math.min(style.corner, w / 4, d / 4));
  const facing = item.facing ?? 0;
  const fx = Math.cos(facing * DEG);
  const fy = Math.sin(facing * DEG);

  switch (item.type) {
    case 'desk': {
      const rot = item.rot ?? 0;
      const c = Math.cos(rot * DEG);
      const s = Math.sin(rot * DEG);
      const h = item.h ?? DESK_HEIGHT;
      const legOff = item.w / 2 - 0.04;
      return [
        prism(rectPoly(x - c * legOff, y - s * legOff, 0.04, item.d - 0.1, rot), 0, h - 0.04, { mat: 'metal' }),
        prism(rectPoly(x + c * legOff, y + s * legOff, 0.04, item.d - 0.1, rot), 0, h - 0.04, { mat: 'metal' }),
        prism(soft(x, y, item.w, item.d, rot), h - 0.04, h, { mat: 'wood' }),
      ];
    }
    case 'table': {
      // Four legs and a top: a desk without the workstation's frame.
      const rot = item.rot ?? 0;
      const h = item.h ?? TABLE_HEIGHT;
      const c = Math.cos(rot * DEG);
      const s = Math.sin(rot * DEG);
      const lx = item.w / 2 - 0.06;
      const ly = item.d / 2 - 0.06;
      const legs = [[-1, -1], [1, -1], [1, 1], [-1, 1]].map(([i, j]) =>
        prism(rectPoly(x + c * lx * i - s * ly * j, y + s * lx * i + c * ly * j, 0.05, 0.05, rot), 0, h - 0.04, { mat: 'metal' }));
      return [...legs, prism(soft(x, y, item.w, item.d, rot), h - 0.04, h, { mat: 'wood' })];
    }
    case 'locker': {
      // A full-height steel column with a slightly inset top, so a bank of
      // lockers reads as separate doors.
      const rot = item.rot ?? 0;
      const h = item.h ?? 1.8;
      return [
        prism(rectPoly(x, y, item.w ?? 0.4, item.d ?? 0.5, rot), 0, h - 0.02, { mat: 'metal' }),
        prism(rectPoly(x, y, (item.w ?? 0.4) - 0.03, (item.d ?? 0.5) - 0.03, rot), h - 0.02, h, { mat: 'steel' }),
      ];
    }
    case 'tree': {
      // A planter, a trunk and a canopy of three tiers, r the canopy radius.
      const r = item.r ?? 0.6;
      const pot = 0.45;
      const trunk = pot + 0.9;
      return [
        prism(ngonPoly(x, y, r * 0.5, n(10)), 0, pot, { mat: 'pot' }),
        prism(ngonPoly(x, y, 0.06, 6), pot, trunk, { mat: 'wood' }),
        prism(ngonPoly(x, y, r * 0.85, n(10), 10), trunk, trunk + r * 0.7, { mat: 'plant' }),
        prism(ngonPoly(x, y, r, n(11), 30), trunk + r * 0.7, trunk + r * 1.5, { mat: 'plant' }),
        prism(ngonPoly(x, y, r * 0.55, n(9), 5), trunk + r * 1.5, trunk + r * 2.1, { mat: 'plantLight' }),
      ];
    }
    case 'counter':
    case 'cabinet':
    case 'storage':
    case 'copier':
      return [prism(rectPoly(x, y, item.w, item.d, item.rot ?? 0), 0, item.h, { mat: item.type === 'copier' ? 'appliance' : item.type === 'counter' ? 'counter' : 'cabinet' })];
    case 'sink':
      return [
        prism(rectPoly(x, y, item.w, item.d), 0, item.h, { mat: 'counter' }),
        prism(soft(x, y, item.w * 0.7, item.d * 0.6), item.h, item.h + 0.01, { mat: 'steel' }),
      ];
    case 'board':
      return [prism(rectPoly(x, y, item.w, item.d, item.rot ?? 0), item.z0, item.z1, { mat: 'board' })];
    case 'roundTable':
      return [
        prism(ngonPoly(x, y, 0.05, 6), 0, item.h - 0.04, { mat: 'metal' }),
        prism(ngonPoly(x, y, item.r, n(16)), item.h - 0.04, item.h, { mat: 'wood' }),
      ];
    case 'chair': {
      const size = item.size ?? 0.5;
      const back = size / 2 - 0.035;
      return [
        prism(ngonPoly(x, y, 0.035, 6), 0, 0.4, { mat: 'metal' }),
        prism(soft(x, y, size, size, facing), 0.4, 0.47, { mat: 'fabric' }),
        prism(soft(x - fx * back, y - fy * back, 0.07, size, facing), 0.47, 0.95, { mat: 'fabric' }),
      ];
    }
    case 'armchair':
      return [
        prism(soft(x, y, 0.5, 0.52, facing), 0, 0.42, { mat: 'fabricB' }),
        prism(soft(x - fx * 0.2, y - fy * 0.2, 0.12, 0.52, facing), 0.42, 0.78, { mat: 'fabricB' }),
      ];
    case 'tub':
      return [
        prism(ngonPoly(x, y, 0.32, n(12)), 0, 0.42, { mat: 'fabricB' }),
        prism(soft(x - fx * 0.22, y - fy * 0.22, 0.12, 0.5, facing), 0.42, 0.74, { mat: 'fabricB' }),
      ];
    case 'stool':
      return [
        prism(ngonPoly(x, y, 0.03, 6), 0, 0.62, { mat: 'metal' }),
        prism(ngonPoly(x, y, 0.18, n(10)), 0.62, 0.67, { mat: 'fabric' }),
      ];
    case 'plant': {
      const r = item.r;
      if (style.facets > 1) {
        // Smoother skins get a rounder canopy: three tiers that swell then taper.
        const z = 0.32;
        return [
          prism(ngonPoly(x, y, r * 0.42, n(8)), 0, z, { mat: 'pot' }),
          prism(ngonPoly(x, y, r * 0.8, n(9), 10), z, z + r * 0.6, { mat: 'plant' }),
          prism(ngonPoly(x, y, r, n(9), 30), z + r * 0.6, z + r * 1.3, { mat: 'plant' }),
          prism(ngonPoly(x, y, r * 0.6, n(8), 5), z + r * 1.3, z + r * 1.9, { mat: 'plantLight' }),
        ];
      }
      return [
        prism(ngonPoly(x, y, r * 0.45, 8), 0, 0.32, { mat: 'pot' }),
        prism(ngonPoly(x, y, r, 9, 10), 0.32, 0.32 + r * 1.3, { mat: 'plant' }),
        prism(ngonPoly(x, y, r * 0.62, 7, 25), 0.32 + r * 1.3, 0.32 + r * 2.0, { mat: 'plantLight' }),
      ];
    }
    case 'toilet':
      return [
        prism(soft(x - fx * 0.24, y - fy * 0.24, 0.18, 0.42, facing), 0, 0.8, { mat: 'ceramic' }),
        prism(ngonPoly(x + fx * 0.06, y + fy * 0.06, 0.19, n(12)), 0, 0.42, { mat: 'ceramic' }),
      ];
    case 'basin':
      return [
        prism(rectPoly(x, y, 0.16, 0.16, facing), 0, 0.78, { mat: 'ceramic' }),
        prism(soft(x, y - 0.02, 0.5, 0.4, facing), 0.78, 0.88, { mat: 'ceramic' }),
      ];
    case 'block':
      return [prism(rectPoly(x, y, item.w, item.d, item.rot ?? 0), item.z0 ?? 0, (item.z0 ?? 0) + item.h, { mat: item.mat })];
    case 'sofa': {
      const w = item.w;
      return [
        prism(soft(x, y, 0.85, w, facing), 0, 0.42, { mat: 'fabricB' }),
        prism(soft(x - fx * 0.35, y - fy * 0.35, 0.15, w, facing), 0.42, 0.8, { mat: 'fabricB' }),
      ];
    }
    case 'stairs': {
      // Treads rise along `facing`; each is a block from the floor so the
      // flight reads as solid from any side.
      const steps = item.steps ?? 9;
      const run = item.d / steps;
      const out = [];
      for (let i = 0; i < steps; i++) {
        const t = -item.d / 2 + run * (i + 0.5);
        out.push(prism(rectPoly(x + fx * t, y + fy * t, run, item.w, facing), 0, (item.rise * (i + 1)) / steps, { mat: 'cabinet' }));
      }
      return out;
    }
    default:
      throw new Error(`unknown furniture type ${item.type}`);
  }
}

// ---------------------------------------------------------------- faces

// Projects one prism. Returns its visible faces (sides then top, which never
// overlap each other for a convex prism) and its screen bounding box.
export function projectPrism(p, view, z0 = p.z0, z1 = p.z1) {
  const [vx, vy] = view.toViewer;
  const bottom = p.poly.map(([x, y]) => view.project(x, y, z0));
  const top = p.poly.map(([x, y]) => view.project(x, y, z1));
  const faces = [];
  const n = p.poly.length;
  for (let i = 0; i < n; i++) {
    const [x0, y0] = p.poly[i];
    const [x1, y1] = p.poly[(i + 1) % n];
    const len = Math.hypot(x1 - x0, y1 - y0) || 1;
    const nx = (y1 - y0) / len;
    const ny = -(x1 - x0) / len;
    if (nx * vx + ny * vy > 1e-6) {
      faces.push({ side: i, nx, ny, pts: [bottom[i], bottom[(i + 1) % n], top[(i + 1) % n], top[i]] });
    }
  }
  faces.push({ side: 'top', pts: top });

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const pt of bottom.concat(top)) {
    if (pt[0] < minX) minX = pt[0];
    if (pt[0] > maxX) maxX = pt[0];
    if (pt[1] < minY) minY = pt[1];
    if (pt[1] > maxY) maxY = pt[1];
  }
  return { faces, bbox: [minX, minY, maxX, maxY] };
}

// ---------------------------------------------------------------- ordering

function projectOnto(poly, ax, ay) {
  let lo = Infinity;
  let hi = -Infinity;
  for (const [x, y] of poly) {
    const d = x * ax + y * ay;
    if (d < lo) lo = d;
    if (d > hi) hi = d;
  }
  return [lo, hi];
}

// Wall pieces meet at junctions where one tucks into the other by up to a
// thickness. Treating that sliver as a real overlap would fall back to a centroid
// guess and occasionally paint a wall cap over its neighbour's face.
const WALL_TOLERANCE = 0.13;
const TOLERANCE = 0.02;

// Returns -1 if a must be drawn before b, 1 if after, 0 if either order is fine.
export function compareFootprints(a, b, view) {
  const [vx, vy] = view.toViewer;
  const tol = a.kind === 'wall' && b.kind === 'wall' ? WALL_TOLERANCE : TOLERANCE;
  let best = null;
  for (const poly of [a.poly, b.poly]) {
    const n = poly.length;
    for (let i = 0; i < n; i++) {
      const [x0, y0] = poly[i];
      const [x1, y1] = poly[(i + 1) % n];
      const len = Math.hypot(x1 - x0, y1 - y0);
      if (len < 1e-9) continue;
      const ax = (y1 - y0) / len;
      const ay = -(x1 - x0) / len;
      const [aLo, aHi] = projectOnto(a.poly, ax, ay);
      const [bLo, bHi] = projectOnto(b.poly, ax, ay);
      const aBelow = aHi - bLo; // overlap if a is on the low side
      const bBelow = bHi - aLo;
      const pen = Math.min(aBelow, bBelow);
      if (pen > tol) continue;
      const facing = ax * vx + ay * vy;
      // Any clean separation gives the right answer, so take the one most aligned
      // with the view. Failing that, the shallowest junction sliver.
      const score = pen <= 0 ? 10 + Math.abs(facing) : -pen;
      if (!best || score > best.score) best = { score, facing, aLow: aBelow <= bBelow };
    }
  }
  if (best) {
    if (Math.abs(best.facing) < 1e-9) return 0;
    // The polygon on the side the camera looks from is nearer, so it goes later.
    const bNearer = best.aLow === best.facing > 0;
    return bNearer ? -1 : 1;
  }
  return null; // footprints genuinely overlap
}

export function compareItems(a, b, view) {
  const byFootprint = compareFootprints(a, b, view);
  if (byFootprint !== null) return byFootprint;
  return compareHeights(a, b);
}

function compareHeights(a, b) {
  // Stacked parts (a seat on its post, a lintel over a door): lower first,
  // because the camera is always above the floor.
  if (a.z0e >= b.z1e - 1e-6) return 1;
  if (b.z0e >= a.z1e - 1e-6) return -1;
  return a.key - b.key;
}

function boxesOverlap(p, q) {
  return p[0] < q[2] && q[0] < p[2] && p[1] < q[3] && q[1] < p[3];
}

// For each item, later items with overlapping screen boxes, in input order.
// Sweep across x instead of scanning every pair. Keep the original pair order:
// it also controls the heap's tie-breaking when equal-depth parts form a cycle.
export function overlapCandidates(items) {
  const candidates = Array.from({ length: items.length }, () => []);
  const byX = items.map((_, i) => i).sort((i, j) => items[i].bbox[0] - items[j].bbox[0] || i - j);
  for (let k = 0; k < byX.length; k++) {
    const i = byX[k], box = items[i].bbox;
    for (let m = k + 1; m < byX.length; m++) {
      const j = byX[m];
      if (items[j].bbox[0] >= box[2]) break;
      if (boxesOverlap(box, items[j].bbox)) candidates[Math.min(i, j)].push(Math.max(i, j));
    }
  }
  for (const row of candidates) row.sort((a, b) => a - b);
  return candidates;
}

// A scene keeps immutable footprints while the build changes only heights.
// Cache their separating-axis result, including null (genuine overlap), but
// recompute height/depth comparisons on every frame. New geometry uses new
// polygon objects, and changing the view direction releases the old cache.
export function createItemOrderer() {
  let vx, vy, cache = new WeakMap();
  return (items, view) => {
    const [x, y] = view.toViewer;
    if (x !== vx || y !== vy) {
      vx = x; vy = y; cache = new WeakMap();
      // A camera tween changes direction every frame. Start caching only
      // after it holds still, instead of allocating a throwaway pair cache.
      return orderBy(items, view, compareItems);
    }
    return orderBy(items, view, (a, b) => {
      let others = cache.get(a.poly);
      if (!others) { others = new WeakMap(); cache.set(a.poly, others); }
      const wallPair = a.kind === 'wall' && b.kind === 'wall';
      let entry = others.get(b.poly);
      if (!entry || entry.wallPair !== wallPair) {
        entry = { wallPair, order: compareFootprints(a, b, view) };
        others.set(b.poly, entry);
      }
      return entry.order === null ? compareHeights(a, b) : entry.order;
    });
  };
}

// Topological sort of items ({poly, z0e, z1e, bbox, key}) into draw order.
// key is the fallback depth; ties and cycles resolve by it, far first.
export function orderItems(items, view) {
  return orderBy(items, view, compareItems);
}

function orderBy(items, view, compare) {
  const n = items.length;
  const succ = Array.from({ length: n }, () => []);
  const indeg = new Array(n).fill(0);
  const candidates = overlapCandidates(items);
  for (let i = 0; i < n; i++) {
    for (const j of candidates[i]) {
      const c = compare(items[i], items[j], view);
      if (c < 0) {
        succ[i].push(j);
        indeg[j]++;
      } else if (c > 0) {
        succ[j].push(i);
        indeg[i]++;
      }
    }
  }

  const heap = new MinHeap((i, j) => items[i].key - items[j].key);
  for (let i = 0; i < n; i++) if (indeg[i] === 0) heap.push(i);
  const done = new Uint8Array(n);
  const out = [];
  let fallback = null, nextFallback = 0;
  while (out.length < n) {
    let i = heap.pop();
    if (i === undefined) {
      // Dense furniture can need hundreds of cycle breaks. Rank once instead
      // of rescanning the whole floor each time; input index preserves the
      // original first-unfinished choice when depths tie.
      fallback ??= items.map((_, k) => k).sort((a, b) => items[a].key - items[b].key || a - b);
      while (done[fallback[nextFallback]]) nextFallback++;
      i = fallback[nextFallback++];
    }
    if (done[i]) continue;
    done[i] = 1;
    out.push(items[i]);
    for (const j of succ[i]) {
      if (--indeg[j] === 0 && !done[j]) heap.push(j);
    }
  }
  return out;
}

class MinHeap {
  constructor(less) {
    this.less = less;
    this.a = [];
  }

  push(v) {
    const a = this.a;
    a.push(v);
    let i = a.length - 1;
    while (i > 0) {
      const p = (i - 1) >> 1;
      if (this.less(a[i], a[p]) >= 0) break;
      [a[i], a[p]] = [a[p], a[i]];
      i = p;
    }
  }

  pop() {
    const a = this.a;
    if (a.length === 0) return undefined;
    const top = a[0];
    const last = a.pop();
    if (a.length > 0) {
      a[0] = last;
      let i = 0;
      for (;;) {
        const l = 2 * i + 1;
        const r = l + 1;
        let m = i;
        if (l < a.length && this.less(a[l], a[m]) < 0) m = l;
        if (r < a.length && this.less(a[r], a[m]) < 0) m = r;
        if (m === i) break;
        [a[i], a[m]] = [a[m], a[i]];
        i = m;
      }
    }
    return top;
  }
}
