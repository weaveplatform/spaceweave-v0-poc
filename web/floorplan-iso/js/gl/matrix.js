// The projection as one matrix. makeView's project is linear in x, y and z,
// and the zoom transform and the canvas size are linear after it, so a plan
// point reaches clip space in a single multiplication on the graphics card.

import { PX_PER_M } from '../frame.js';

// clipMatrix maps (x, y, z, 1) in plan metres to clip space, column-major.
// The columns are read off view.project itself, at the origin and one metre
// along each axis, so the canvas cannot drift from the labels and outlines
// the SVG places with the same function. size is in CSS pixels: a point lands
// on the pixel the SVG's viewport transform would put it on, whatever the
// drawing buffer's resolution. Depth is negated because project's depth grows
// towards the viewer and clip z grows away.
export function clipMatrix(view, transform, [width, height], depthRange) {
  const origin = view.project(0, 0, 0);
  const columns = [view.project(1, 0, 0), view.project(0, 1, 0), view.project(0, 0, 1)]
    .map((p) => p.map((v, i) => v - origin[i]));
  columns.push(origin);
  const sx = (2 * transform.k * PX_PER_M) / width;
  const sy = (-2 * transform.k * PX_PER_M) / height;
  const sz = -1 / depthRange;
  const m = new Float32Array(16);
  columns.forEach(([x, y, depth], c) => {
    m[c * 4] = sx * x;
    m[c * 4 + 1] = sy * y;
    m[c * 4 + 2] = sz * depth;
  });
  m[12] += (2 * transform.x) / width - 1;
  m[13] += 1 - (2 * transform.y) / height;
  m[15] = 1;
  return m;
}

// pictureMatrix maps (x, y, z, 1) in plan metres to the picture's own units:
// the SVG's user units, which are CSS pixels before the zoom transform. It is
// the first two rows of clipMatrix without the zoom and the canvas size, as
// four columns of two, for anything fixed to the floor that the zoom must
// scale with the picture and not slide across it.
export function pictureMatrix(view) {
  const origin = view.project(0, 0, 0);
  const m = new Float32Array(8);
  [view.project(1, 0, 0), view.project(0, 1, 0), view.project(0, 0, 1)].forEach((p, c) => {
    m[c * 2] = PX_PER_M * (p[0] - origin[0]);
    m[c * 2 + 1] = PX_PER_M * (p[1] - origin[1]);
  });
  m[6] = PX_PER_M * origin[0];
  m[7] = PX_PER_M * origin[1];
  return m;
}

// The depth that maps to clip z of -1 and 1. A point's depth is at most half
// the plan's diagonal plus its height; the 20 m covers height and a slab
// wider than the plan box. It is a guess that gl-matrix.test.js holds to
// account: outside the range a face is clipped away without a trace.
export function depthRangeOf(plan) {
  return Math.hypot(plan.WIDTH, plan.DEPTH) + 20;
}

// The drawing buffer's size for a stage of width by height CSS pixels. Beyond
// max the graphics card refuses the buffer, so a huge window is drawn at the
// largest size it allows and stretched; zero would be refused as well.
export function canvasSize(width, height, dpr, max) {
  const side = (css) => Math.max(1, Math.min(max, Math.round(css * dpr)));
  return [side(width), side(height)];
}
