import { test } from 'node:test';
import assert from 'node:assert/strict';
import { canvasSize, clipMatrix, depthRangeOf, pictureMatrix } from '../js/gl/matrix.js';
import { PX_PER_M } from '../js/frame.js';
import { PRESETS, makeView } from '../js/projection.js';
import { WALL_BUILD_HEIGHT } from '../js/gl/span.js';
import { PLAN, wallBlocks } from './gl-fixture.mjs';

const SIZE = [1440, 1000];
const VIEWS = [PRESETS.iso, PRESETS.bird, PRESETS.plan, { theta: 135, phi: 35.26 }];
const SCALES = [0.2, 1, 12];
const corners = wallBlocks(WALL_BUILD_HEIGHT).flatMap((block) => block.poly);

// What the graphics card does with the matrix: column-major, w left at 1.
const apply = (m, [x, y, z]) => [0, 1, 2].map((r) => m[r] * x + m[4 + r] * y + m[8 + r] * z + m[12 + r]);

function eachPoint(visit) {
  for (const angles of VIEWS) {
    const view = makeView({ ...angles, cx: PLAN.WIDTH / 2, cy: PLAN.DEPTH / 2 });
    for (const k of SCALES) {
      // Off-centre and not round, so a dropped or swapped translation shows.
      const transform = { k, x: 700.25 - 31 * k, y: 480.5 + 17 * k };
      const m = clipMatrix(view, transform, SIZE, depthRangeOf(PLAN));
      for (const [x, y] of corners) for (const z of [0, 3]) visit({ view, transform, m, point: [x, y, z] });
    }
  }
}

test('clip coordinates are the SVG\'s pixels', () => {
  let checked = 0;
  eachPoint(({ view, transform, m, point }) => {
    const [sx, sy] = view.project(...point);
    const [cx, cy] = apply(m, point);
    const px = ((cx + 1) / 2) * SIZE[0];
    const py = ((1 - cy) / 2) * SIZE[1];
    assert.ok(Math.abs(px - (transform.k * PX_PER_M * sx + transform.x)) < 1e-3, `x at scale ${transform.k}`);
    assert.ok(Math.abs(py - (transform.k * PX_PER_M * sy + transform.y)) < 1e-3, `y at scale ${transform.k}`);
    checked++;
  });
  assert.equal(checked, VIEWS.length * SCALES.length * corners.length * 2);
  const m = clipMatrix(makeView(PRESETS.iso), { k: 1, x: 0, y: 0 }, SIZE, 30);
  assert.ok(m instanceof Float32Array && m.length === 16);
  assert.deepEqual([m[3], m[7], m[11], m[15]], [0, 0, 0, 1], 'w stays 1');
});

test('picture coordinates are the SVG\'s user units, whatever the zoom', () => {
  for (const angles of VIEWS) {
    const view = makeView({ ...angles, cx: PLAN.WIDTH / 2, cy: PLAN.DEPTH / 2 });
    const m = pictureMatrix(view);
    assert.ok(m instanceof Float32Array && m.length === 8, 'four columns of two');
    for (const [x, y] of corners) {
      for (const z of [0, 3]) {
        const [sx, sy] = view.project(x, y, z);
        // What the graphics card does with a matrix of four columns and two rows.
        const got = [0, 1].map((r) => m[r] * x + m[2 + r] * y + m[4 + r] * z + m[6 + r]);
        assert.ok(Math.abs(got[0] - PX_PER_M * sx) < 1e-3 && Math.abs(got[1] - PX_PER_M * sy) < 1e-3);
      }
    }
  }
});

test('depth stays in range and nearer is smaller', () => {
  for (const angles of VIEWS) {
    const view = makeView({ ...angles, cx: PLAN.WIDTH / 2, cy: PLAN.DEPTH / 2 });
    const m = clipMatrix(view, { k: 1, x: 0, y: 0 }, SIZE, depthRangeOf(PLAN));
    const seen = corners.flatMap(([x, y]) => [0, 3].map((z) => ({ depth: view.project(x, y, z)[2], z: apply(m, [x, y, z])[2] })));
    for (const p of seen) assert.ok(p.z > -1 && p.z < 1, `clip z ${p.z}`);
    seen.sort((a, b) => a.depth - b.depth);
    let stepped = 0;
    for (let i = 1; i < seen.length; i++) {
      // Float32 rounding may level two depths a hair apart; it must never reverse them.
      if (seen[i].depth - seen[i - 1].depth > 1e-3) {
        assert.ok(seen[i].z < seen[i - 1].z, 'the nearer point has the smaller clip z');
        stepped++;
      } else assert.ok(seen[i].z <= seen[i - 1].z + 1e-6);
    }
    // Seen from straight above, depth is height alone: two levels, one step.
    assert.ok(stepped >= 1);
  }
  assert.equal(depthRangeOf({ WIDTH: 3, DEPTH: 4 }), 25);
});

test('the canvas size is device pixels, clamped', () => {
  assert.deepEqual(canvasSize(1440, 1000, 2, 4096), [2880, 2000]);
  assert.deepEqual(canvasSize(1440, 1000, 2, 2048), [2048, 2000]);
  assert.deepEqual(canvasSize(0, 0, 1, 4096), [1, 1]);
  assert.deepEqual(canvasSize(1119.5, 800.2, 1, 4096), [1120, 800]);
});
