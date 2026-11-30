// Lasso selection: the pointer's path, in screen metres, closed into a
// polygon. An item is caught when the centre of its footprint, on the
// floor, projects inside it: so a lasso drawn in an iso view catches what
// it looks like it catches, whatever the item's height.

import { pointInPolygon } from '../geometry.js';

// MIN_STEP drops pointer samples closer than this (screen metres) to the
// last one kept: a slow drag otherwise makes a polygon of thousands of
// points, all tested for every item.
const MIN_STEP = 0.05;

export function createLasso() {
  const points = [];
  return {
    get points() { return points; },
    add([sx, sy]) {
      const last = points.at(-1);
      if (!last || Math.hypot(sx - last[0], sy - last[1]) >= MIN_STEP) points.push([sx, sy]);
    },
    // A lasso of fewer than three points, or one too small to mean
    // anything, is a click on the floor.
    get closed() {
      if (points.length < 3) return false;
      const xs = points.map((p) => p[0]);
      const ys = points.map((p) => p[1]);
      return Math.max(...xs) - Math.min(...xs) > 0.1 || Math.max(...ys) - Math.min(...ys) > 0.1;
    },
  };
}

/** The ids of items whose floor centre projects inside the lasso. */
export function lassoHits(points, items, view) {
  if (points.length < 3) return [];
  return items.filter((item) => {
    const [sx, sy] = view.project(item.x, item.y, 0);
    return pointInPolygon([sx, sy], points);
  }).map((item) => item.id);
}
