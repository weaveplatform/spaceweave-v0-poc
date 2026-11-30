import { test } from 'node:test';
import assert from 'node:assert/strict';
import { makeView, ISO_ELEVATION, PRESETS } from '../js/projection.js';

const close = (a, b, eps = 1e-9) => assert.ok(Math.abs(a - b) < eps, `${a} ≉ ${b}`);

test('straight down with no azimuth is the plan as drawn', () => {
  const v = makeView({ theta: 0, phi: 90, cx: 2, cy: 3 });
  const [sx, sy] = v.project(5, 7, 1.5);
  close(sx, 3);
  close(sy, 4); // height adds nothing when looking straight down
});

test('true isometric foreshortens all three axes equally', () => {
  const v = makeView(PRESETS.iso);
  const len = ([x, y, z]) => {
    const [sx, sy] = v.project(x, y, z);
    return Math.hypot(sx, sy);
  };
  close(len([1, 0, 0]), len([0, 1, 0]));
  close(len([1, 0, 0]), len([0, 0, 1]));
  close(PRESETS.iso.phi, ISO_ELEVATION);
});

test('a full turn of azimuth is the identity', () => {
  const a = makeView({ theta: 20, phi: 40 }).project(3, -2, 1);
  const b = makeView({ theta: 380, phi: 40 }).project(3, -2, 1);
  a.forEach((v, i) => close(v, b[i]));
});

test('higher points are nearer the camera, and toViewer is a unit vector', () => {
  const v = makeView(PRESETS.iso);
  assert.ok(v.project(1, 1, 2)[2] > v.project(1, 1, 0)[2]);
  close(Math.hypot(...v.toViewer), 1);
});

test('unproject inverts project on the floor and at height, in every view', async () => {
  const { makeView, PRESETS, MIN_EDIT_ELEVATION } = await import('../js/projection.js');
  const views = [...Object.values(PRESETS), { theta: 73, phi: 20 }, { theta: -170, phi: 64 }];
  for (const preset of views) {
    const view = makeView({ ...preset, cx: 7, cy: -3 });
    for (const [x, y, z] of [[0, 0, 0], [12.5, 4.25, 0], [-3, 9, 1.2]]) {
      const [sx, sy] = view.project(x, y, z);
      const [ux, uy] = view.unproject(sx, sy, z);
      assert.ok(Math.abs(ux - x) < 1e-9 && Math.abs(uy - y) < 1e-9, `${JSON.stringify(preset)} (${x}, ${y}, ${z}) → (${ux}, ${uy})`);
    }
    const [ax, ay] = view.project(2, 3, 0);
    const [bx, by] = view.project(2.5, 2.25, 0);
    const [dx, dy] = view.unprojectDelta(bx - ax, by - ay);
    assert.ok(Math.abs(dx - 0.5) < 1e-9 && Math.abs(dy + 0.75) < 1e-9, `delta under ${JSON.stringify(preset)}`);
    assert.equal(view.canUnproject, true);
  }
  assert.equal(makeView({ theta: 0, phi: MIN_EDIT_ELEVATION - 1 }).canUnproject, false);
});
