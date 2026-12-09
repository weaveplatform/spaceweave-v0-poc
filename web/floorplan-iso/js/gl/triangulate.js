// Ear clipping for the ground: room polygons and floor patches can be concave
// and can carry holes, unlike block footprints, which are always convex and
// need only a fan. No DOM and no d3, so Node tests exercise it directly.

const cross = (a, b, c) => (b[0] - a[0]) * (c[1] - a[1]) - (b[1] - a[1]) * (c[0] - a[0]);

function ringArea(points, ring) {
  let a = 0;
  for (let i = 0; i < ring.length; i++) {
    const p = points[ring[i]];
    const q = points[ring[(i + 1) % ring.length]];
    a += p[0] * q[1] - q[0] * p[1];
  }
  return a / 2;
}

// A vertex that repeats its predecessor adds a zero-length edge, which makes
// every ear test around it ambiguous. The closing vertex counts as a
// predecessor of the first, so a ring written with its start repeated works.
function dedupe(points, ring) {
  const out = [];
  for (const i of ring) {
    const last = out[out.length - 1];
    if (last === undefined || points[last][0] !== points[i][0] || points[last][1] !== points[i][1]) out.push(i);
  }
  while (out.length > 1) {
    const a = points[out[0]];
    const b = points[out[out.length - 1]];
    if (a[0] !== b[0] || a[1] !== b[1]) break;
    out.pop();
  }
  return out;
}

const inTriangle = (p, a, b, c) => cross(a, b, p) >= 0 && cross(b, c, p) >= 0 && cross(c, a, p) >= 0;

// Is the diagonal from ring[k] towards b inside the polygon at that corner?
// The ring is counter-clockwise, so the interior lies to the left of travel.
function locallyInside(points, ring, k, b) {
  const n = ring.length;
  const a = points[ring[k]];
  const prev = points[ring[(k + n - 1) % n]];
  const next = points[ring[(k + 1) % n]];
  if (cross(prev, a, next) > 0) return cross(a, next, b) >= 0 && cross(a, b, prev) >= 0;
  return !(cross(a, prev, b) > 0 && cross(a, b, next) > 0);
}

// The position in the merged ring of the vertex a hole's right-most vertex
// should be bridged to: shoot a ray towards +x, take the nearer end of the
// first edge it hits, then prefer any reflex vertex inside the triangle that
// makes, because the end of the edge may be hidden behind it.
function bridgeTarget(points, ring, m) {
  const [hx, hy] = points[m];
  const n = ring.length;
  let qx = Infinity;
  let best = -1;
  for (let k = 0; k < n; k++) {
    const p = points[ring[k]];
    const q = points[ring[(k + 1) % n]];
    if (!((hy <= p[1] && hy >= q[1]) || (hy >= p[1] && hy <= q[1])) || p[1] === q[1]) continue;
    const x = p[0] + ((hy - p[1]) * (q[0] - p[0])) / (q[1] - p[1]);
    if (x >= hx && x < qx) {
      qx = x;
      best = p[0] > q[0] ? k : (k + 1) % n;
      if (x === hx) return best;
    }
  }
  if (best < 0) return -1;
  const mp = points[ring[best]];
  const tri = hy < mp[1] ? [[hx, hy], [qx, hy], mp] : [[qx, hy], [hx, hy], mp];
  let tanMin = Infinity;
  let pick = best;
  for (let k = 0; k < n; k++) {
    const p = points[ring[k]];
    if (!(p[0] >= hx && p[0] <= mp[0] && p[0] !== hx && inTriangle(p, tri[0], tri[1], tri[2]))) continue;
    const t = Math.abs(hy - p[1]) / (p[0] - hx);
    if (locallyInside(points, ring, k, [hx, hy]) && (t < tanMin || (t === tanMin && p[0] > points[ring[pick]][0]))) {
      pick = k;
      tanMin = t;
    }
  }
  return pick;
}

// Joins one hole into the outer ring through a two-way bridge, so the result
// is a single ring that visits both bridge ends twice.
function joinHole(points, ring, hole) {
  let m = 0;
  for (let i = 1; i < hole.length; i++) if (points[hole[i]][0] > points[hole[m]][0]) m = i;
  const start = hole[m];
  const at = bridgeTarget(points, ring, start);
  if (at < 0) return ring;
  const around = [...hole.slice(m), ...hole.slice(0, m)];
  return [...ring.slice(0, at + 1), ...around, start, ring[at], ...ring.slice(at + 1)];
}

// triangulate turns [outer, ...holes] into triangles. `points` is every ring's
// vertices in order, so a caller can attach its own attributes by index;
// `triangles` indexes into it, three per triangle, counter-clockwise. Either
// winding is accepted for every ring.
export function triangulate(rings) {
  const points = [];
  const spans = rings.map((r) => {
    const from = points.length;
    for (const p of r) points.push(p);
    return Array.from({ length: r.length }, (_, i) => from + i);
  });
  const triangles = [];
  if (!rings.length) return { points, triangles };

  let outer = dedupe(points, spans[0]);
  if (outer.length < 3) return { points, triangles };
  if (ringArea(points, outer) < 0) outer.reverse();

  const holes = [];
  for (const span of spans.slice(1)) {
    const hole = dedupe(points, span);
    if (hole.length < 3) continue;
    if (ringArea(points, hole) > 0) hole.reverse();
    holes.push(hole);
  }
  // Right-most first: a later hole's ray then meets the outer ring or an
  // already joined hole, never a hole still waiting to be joined.
  const rightmost = (h) => Math.max(...h.map((i) => points[i][0]));
  holes.sort((a, b) => rightmost(b) - rightmost(a));
  for (const hole of holes) outer = joinHole(points, outer, hole);

  clip(points, outer, triangles);
  return { points, triangles };
}

function clip(points, ring, out) {
  const same = (a, b) => a[0] === b[0] && a[1] === b[1];
  while (ring.length > 3) {
    const n = ring.length;
    let ear = -1;
    let flattest = -1;
    let flattestArea = Infinity;
    for (let k = 0; k < n && ear < 0; k++) {
      const a = points[ring[(k + n - 1) % n]];
      const b = points[ring[k]];
      const c = points[ring[(k + 1) % n]];
      const area = cross(a, b, c);
      if (Math.abs(area) < flattestArea) {
        flattestArea = Math.abs(area);
        flattest = k;
      }
      if (area <= 0) continue;
      // Vertices at a corner's own coordinates are the bridge copies of it,
      // not intruders.
      let blocked = false;
      for (let j = 0; j < n && !blocked; j++) {
        const p = points[ring[j]];
        if (same(p, a) || same(p, b) || same(p, c)) continue;
        blocked = inTriangle(p, a, b, c);
      }
      if (!blocked) ear = k;
    }
    // No ear means a degenerate or self-touching ring, such as a zero-width
    // slit. Dropping the flattest corner removes the slit's tip first and
    // guarantees progress, where waiting for an ear would never end.
    const k = ear >= 0 ? ear : flattest;
    const a = ring[(k + n - 1) % n];
    const b = ring[k];
    const c = ring[(k + 1) % n];
    // A flat or reversed corner adds no area; emitting it would add negative
    // area or a sliver.
    if (cross(points[a], points[b], points[c]) > 0) out.push(a, b, c);
    ring.splice(k, 1);
  }
  if (ring.length === 3 && cross(points[ring[0]], points[ring[1]], points[ring[2]]) > 0) out.push(ring[0], ring[1], ring[2]);
}
