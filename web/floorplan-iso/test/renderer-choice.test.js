import { test } from 'node:test';
import assert from 'node:assert/strict';
import { IMPLEMENTED, chooseRenderer, knownRenderer } from '../js/renderer-choice.js';

test('WebGL is the default where WebGL2 exists and SVG is the fallback', () => {
  assert.deepEqual([...IMPLEMENTED], ['svg', 'webgl']);
  // Nothing asked for, or something that is not a renderer's name: the
  // browser decides.
  for (const search of ['', '?plan=large-floor', '?renderer=webgl', '?plan=large-floor&renderer=webgl', '?renderer=canvas', '?renderer=', '?renderer=WEBGL', '?renderer=SVG', '?plan=svg']) {
    assert.equal(chooseRenderer({ search, webgl2: true }), 'webgl', `${search || '(no query)'}, WebGL2`);
    assert.equal(chooseRenderer({ search, webgl2: false }), 'svg', `${search || '(no query)'}, no WebGL2`);
  }
  for (const search of ['?renderer=svg', '?plan=large-floor&renderer=svg', '?renderer=svg&skin=neon']) {
    for (const webgl2 of [true, false]) {
      assert.equal(chooseRenderer({ search, webgl2 }), 'svg', `${search}, WebGL2 ${webgl2}`);
    }
  }
  assert.equal(knownRenderer('svg'), 'svg');
  assert.equal(knownRenderer('webgl'), 'webgl');
});

test('an unknown renderer name is an error', () => {
  assert.throws(() => knownRenderer('canvas'), { message: 'unknown renderer: canvas' });
  assert.throws(() => knownRenderer(undefined), { message: 'unknown renderer: undefined' });
});
