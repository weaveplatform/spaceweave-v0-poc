import { test } from 'node:test';
import assert from 'node:assert/strict';
import { IMPLEMENTED, chooseRenderer, knownRenderer } from '../js/renderer-choice.js';

test('the SVG renderer is chosen until another is implemented', () => {
  assert.deepEqual([...IMPLEMENTED], ['svg']);
  for (const search of ['', '?renderer=svg', '?renderer=webgl', '?plan=large-floor&renderer=webgl', '?renderer=canvas', '?renderer=']) {
    for (const webgl2 of [true, false]) {
      assert.equal(chooseRenderer({ search, webgl2 }), 'svg', `${search || '(no query)'}, WebGL2 ${webgl2}`);
    }
  }
  assert.equal(knownRenderer('svg'), 'svg');
});

test('an unknown renderer name is an error', () => {
  assert.throws(() => knownRenderer('webgl'), { message: 'unknown renderer: webgl' });
  assert.throws(() => knownRenderer('canvas'), { message: 'unknown renderer: canvas' });
  assert.throws(() => knownRenderer(undefined), { message: 'unknown renderer: undefined' });
});
