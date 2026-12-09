import { test } from 'node:test';
import assert from 'node:assert/strict';
import { WALL_BUILD_HEIGHT, shaderSpan } from '../js/gl/span.js';
import { blockSpan, growth } from '../js/frame.js';
import { PLAN, wallBlocks } from './gl-fixture.mjs';

const row = (block, z0, z1) => JSON.stringify([block.poly, z0, z1, block.mat]);

test('walls built once and capped equal walls built at each height', () => {
  const once = wallBlocks(WALL_BUILD_HEIGHT);
  // The floor must hold every kind of wall block, or the comparison proves less than it says.
  assert.ok(PLAN.walls.some((w) => w.openings?.some((o) => o.kind === 'door')), 'a door');
  assert.ok(PLAN.walls.some((w) => w.openings?.some((o) => o.kind === 'double-door')), 'a double door');
  assert.ok(PLAN.walls.some((w) => w.openings?.some((o) => o.kind === 'window')), 'a window');
  assert.ok(PLAN.VOIDS.length, 'a void');
  for (const wallHeight of [0.3, 1.2, 2.0, 2.1, 2.7, 3]) {
    const capped = [];
    for (const block of once) {
      const span = shaderSpan({ ...block, delay: 0 }, { wallHeight, cut: false, cutHeight: 0, build: 1 });
      if (span) capped.push(row(block, span[0], span[1]));
    }
    const built = wallBlocks(wallHeight).map((block) => row(block, block.z0, block.z1));
    assert.ok(built.length > 0);
    assert.deepEqual(capped.sort(), built.sort(), `wall height ${wallHeight}`);
  }
});

test('a cut and the build change the span as the SVG renderer changes it', () => {
  const once = wallBlocks(WALL_BUILD_HEIGHT);
  let compared = 0, hidden = 0;
  for (const wallHeight of [0.3, 2.1, 2.7]) {
    const at = wallBlocks(wallHeight);
    // Same order from both builds wherever a block survives the cap.
    const survivors = once.filter((block) => shaderSpan({ ...block, delay: 0 }, { wallHeight, cut: false, cutHeight: 0, build: 1 }));
    assert.equal(survivors.length, at.length);
    survivors.forEach((block, i) => {
      for (const cut of [false, true]) {
        for (const cutHeight of [0, 0.3, 1]) {
          for (const build of [0, 0.05, 0.3, 1]) {
            const delay = 0.04 * (i % 7);
            const want = blockSpan(at[i].z0, at[i].z1, { cut, cutHeight, growth: growth(build, delay) });
            const got = shaderSpan({ ...block, delay }, { wallHeight, cut, cutHeight, build });
            assert.deepEqual(got, want, `height ${wallHeight}, cut ${cut} at ${cutHeight}, build ${build}`);
            compared++;
            if (!want) hidden++;
          }
        }
      }
    });
  }
  assert.ok(compared > 500 && hidden > 0 && hidden < compared);
});

test('furniture is neither capped nor cut short of its own height', () => {
  const block = { kind: 'furniture', z0: 0.7, z1: 2.4, delay: 0 };
  assert.deepEqual(shaderSpan(block, { wallHeight: 0.3, cut: false, cutHeight: 0, build: 1 }), [0.7, 2.4]);
  assert.equal(shaderSpan(block, { wallHeight: 0.3, cut: false, cutHeight: 0, build: 0 }), null);
});
