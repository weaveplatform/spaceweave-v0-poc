// The frame rules every renderer shares. Each expectation is what the scene
// computed inline before the rules were moved out of it.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { blockSpan, cutSettings, growth } from '../js/frame.js';

// d3.easeCubicOut, written as d3 writes it.
const easeCubicOut = (t) => --t * t * t + 1;

test("growth eases from a block's delay over 0.22 of the build", () => {
  assert.equal(growth(0.3, 0.42), 0, "before the block's delay");
  assert.equal(growth(0.42, 0.42), 0, 'at the delay');
  assert.equal(growth(0.64, 0.42), 1, 'a full 0.22 later');
  assert.equal(growth(1, 0.42), 1, 'long after');
  assert.equal(growth(0.53, 0.42), easeCubicOut((0.53 - 0.42) / 0.22));
  // Identical to the bit, not merely close, across the whole build.
  for (let build = 0; build <= 1; build += 1 / 512) {
    for (const delay of [0, 0.1234, 0.38, 0.42, 0.68, 0.75, 0.8]) {
      const t = Math.max(0, Math.min(1, (build - delay) / 0.22));
      assert.ok(Object.is(growth(build, delay), easeCubicOut(t)), `build ${build}, delay ${delay}`);
    }
  }
});

test('cutSettings follows the cutaway mode and clamps the cut height', () => {
  const state = { wallHeight: 1.5, cutaway: true, cutawayMode: 'exterior', cutHeight: 0.3 };
  assert.deepEqual(cutSettings(state, false), { cutHeight: 0.3, mode: 'exterior' });
  assert.deepEqual(cutSettings(state, true), { cutHeight: 0.3, mode: 'exterior' });
  assert.deepEqual(cutSettings({ ...state, cutawayMode: 'room' }, true), { cutHeight: 0.3, mode: 'room' });
  assert.deepEqual(cutSettings({ ...state, cutawayMode: 'room' }, false), { cutHeight: 0.3, mode: null },
    'room mode with no active room cuts nothing');
  assert.deepEqual(cutSettings({ ...state, cutawayMode: 'none' }, true), { cutHeight: 0.3, mode: null });

  // With no mode given, the active room decides.
  assert.equal(cutSettings({ ...state, cutawayMode: undefined }, true).mode, 'room');
  assert.equal(cutSettings({ ...state, cutawayMode: undefined }, false).mode, 'exterior');

  assert.deepEqual(cutSettings({ ...state, cutaway: false }, true), { cutHeight: 0.3, mode: null });
  assert.deepEqual(cutSettings({ ...state, cutHeight: 1.5 }, false), { cutHeight: 1.5, mode: null },
    'a cut at wall height cuts nothing');
  assert.deepEqual(cutSettings({ ...state, cutHeight: 4 }, false), { cutHeight: 1.5, mode: null },
    'a cut above wall height is clamped to it');
  assert.deepEqual(cutSettings({ ...state, cutHeight: -1 }, false), { cutHeight: 0, mode: 'exterior' });
  assert.deepEqual(cutSettings({ ...state, cutHeight: undefined }, false), { cutHeight: 0.3, mode: 'exterior' });
  assert.deepEqual(cutSettings({ ...state, cutHeight: undefined, wallHeight: 0.2 }, false), { cutHeight: 0.2, mode: null });
});

test('blockSpan cuts, hides and grows a block', () => {
  const whole = { cut: false, cutHeight: 0.3, growth: 1 };
  assert.deepEqual(blockSpan(0, 1.5, whole), [0, 1.5]);
  assert.deepEqual(blockSpan(0, 1.5, { ...whole, cut: true }), [0, 0.3]);
  assert.deepEqual(blockSpan(0, 0.2, { ...whole, cut: true }), [0, 0.2], 'a block below the cut keeps its top');
  assert.equal(blockSpan(0.3, 1.5, { ...whole, cut: true }), null, 'a base at the cut height');
  assert.equal(blockSpan(0.9, 1.5, { ...whole, cut: true }), null, 'a base above the cut height');
  assert.deepEqual(blockSpan(0.9, 1.5, whole), [0.9, 1.5], 'the same block when its wall is not cut');

  assert.equal(blockSpan(0, 1.5, { ...whole, growth: 0 }), null, "build before the block's delay");
  assert.equal(blockSpan(0, 1.5, { ...whole, growth: 0.0019 }), null);
  assert.deepEqual(blockSpan(0, 1.5, { ...whole, growth: 0.002 }), [0, 1.5 * 0.002]);
  assert.deepEqual(blockSpan(0.4, 1.5, { ...whole, growth: 0.5 }), [0.2, 0.75]);
  assert.deepEqual(blockSpan(0.1, 1.5, { cut: true, cutHeight: 0.3, growth: 0.5 }), [0.05, 0.15], 'cut first, then grown');
});
