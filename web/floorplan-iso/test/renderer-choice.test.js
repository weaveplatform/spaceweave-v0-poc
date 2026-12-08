import { test } from 'node:test';
import assert from 'node:assert/strict';
import { IMPLEMENTED, chooseRenderer, knownRenderer } from '../js/renderer-choice.js';

test('the WebGL renderer is chosen only by the URL, where WebGL2 is present', () => {
  assert.deepEqual([...IMPLEMENTED], ['svg', 'webgl']);
  for (const search of ['?renderer=webgl', '?plan=large-floor&renderer=webgl']) {
    assert.equal(chooseRenderer({ search, webgl2: true }), 'webgl', search);
    assert.equal(chooseRenderer({ search, webgl2: false }), 'svg', `${search}, no WebGL2`);
  }
  for (const search of ['', '?renderer=svg', '?renderer=canvas', '?renderer=', '?renderer=WEBGL', '?plan=webgl']) {
    for (const webgl2 of [true, false]) {
      assert.equal(chooseRenderer({ search, webgl2 }), 'svg', `${search || '(no query)'}, WebGL2 ${webgl2}`);
    }
  }
  assert.equal(knownRenderer('svg'), 'svg');
  assert.equal(knownRenderer('webgl'), 'webgl');
});

test('an unknown renderer name is an error', () => {
  assert.throws(() => knownRenderer('canvas'), { message: 'unknown renderer: canvas' });
  assert.throws(() => knownRenderer(undefined), { message: 'unknown renderer: undefined' });
});
