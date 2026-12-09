import { test } from 'node:test';
import assert from 'node:assert/strict';
import { triangulate } from '../js/gl/triangulate.js';
import { pointInPolygon, polygonArea } from '../js/geometry.js';

const square = [[0, 0], [4, 0], [4, 4], [0, 4]];
const ell = [[0, 0], [4, 0], [4, 1], [1, 1], [1, 4], [0, 4]];
const hole = [[1, 1], [2, 1], [2, 2], [1, 2]];

const triArea = (pts, t, i) => {
  const [a, b, c] = [pts[t[i]], pts[t[i + 1]], pts[t[i + 2]]];
  return ((b[0] - a[0]) * (c[1] - a[1]) - (b[1] - a[1]) * (c[0] - a[0])) / 2;
};

// Covers the polygon exactly when the areas add up to the expected total and
// every triangle's centre is inside the outer ring and outside each hole.
function checkCover(rings, expected) {
  const { points, triangles } = triangulate(rings);
  assert.equal(points.length, rings.reduce((n, r) => n + r.length, 0));
  assert.equal(triangles.length % 3, 0);
  let sum = 0;
  for (let i = 0; i < triangles.length; i += 3) {
    const area = triArea(points, triangles, i);
    assert.ok(area > 0, 'triangles are counter-clockwise');
    sum += area;
    const centre = [0, 1].map((d) => (points[triangles[i]][d] + points[triangles[i + 1]][d] + points[triangles[i + 2]][d]) / 3);
    assert.ok(pointInPolygon(centre, rings[0]), 'centre inside the outer ring');
    for (const h of rings.slice(1)) assert.ok(!pointInPolygon(centre, h), 'centre outside every hole');
  }
  assert.ok(Math.abs(sum - expected) < 1e-9, `area ${sum} vs ${expected}`);
}

test('triangles cover a convex, a concave and a holed polygon exactly', () => {
  checkCover([square], 16);
  checkCover([ell], polygonArea(ell));
  assert.equal(polygonArea(ell), 7);
  checkCover([square, hole], 15);
});

test('holes are joined whichever way each ring is wound and in any order', () => {
  const hole2 = [[3, 2.5], [3.5, 2.5], [3.5, 3.5], [3, 3.5]];
  const rev = (r) => [...r].reverse();
  checkCover([square, hole, hole2], 16 - 1 - 0.5);
  checkCover([rev(square), rev(hole), hole2], 16 - 1 - 0.5);
  checkCover([square, hole2, hole], 16 - 1 - 0.5);
});

test('a slit ring and a reversed ring still triangulate', () => {
  // In along y = 2.5 and back out along the same edge: no width, no area.
  const slit = [[0, 0], [4, 0], [4, 4], [0, 4], [0, 2.5], [2, 2.5], [0, 2.5]];
  const { points, triangles } = triangulate([slit]);
  assert.equal(triangles.length % 3, 0);
  assert.ok(triangles.every((i) => Number.isInteger(i) && i >= 0 && i < points.length));
  let sum = 0;
  for (let i = 0; i < triangles.length; i += 3) sum += triArea(points, triangles, i);
  assert.ok(Math.abs(sum - 16) < 1e-9);

  checkCover([[...square].reverse()], 16);
  checkCover([[...ell].reverse()], 7);
  // A repeated vertex and a closed ring (first point written again) are dropped.
  checkCover([[[0, 0], [4, 0], [4, 0], [4, 4], [0, 4], [0, 0]]], 16);
});

test('rings with nothing to fill return no triangles', () => {
  assert.deepEqual(triangulate([]).triangles, []);
  assert.deepEqual(triangulate([[[0, 0], [1, 1]]]).triangles, []);
  assert.deepEqual(triangulate([[[0, 0], [1, 1], [2, 2]]]).triangles, []);
});
