// Skin tokens as shader numbers, with the fixture's parser so the test
// needs no browser.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { toRgba } from '../js/gl/colours.js';
import { parseColour as parse } from './gl-fixture.mjs';

test('a CSS colour becomes four numbers', () => {
  assert.deepEqual(toRgba('#000000', parse), [0, 0, 0, 1]);
  assert.deepEqual(toRgba('#ffffff', parse), [1, 1, 1, 1]);
  assert.deepEqual(toRgba('#38e1ff', parse), [0x38 / 255, 0xe1 / 255, 1, 1]);
  assert.deepEqual(toRgba('#33669900', parse), [0.2, 0.4, 0.6, 0]);
  for (const channel of toRgba('#1d232980', parse)) assert.ok(channel >= 0 && channel <= 1);
  assert.equal(toRgba('#1d232980', parse)[3], 128 / 255);
});

test('the page parser is the default', () => {
  const had = Object.getOwnPropertyDescriptor(globalThis, 'd3');
  globalThis.d3 = { color: parse };
  try {
    assert.deepEqual(toRgba('#ff0000'), [1, 0, 0, 1]);
  } finally {
    if (had) Object.defineProperty(globalThis, 'd3', had);
    else delete globalThis.d3;
  }
});

test('a token that is no colour is refused', () => {
  assert.throws(() => toRgba('', parse), /not a colour: ""/);
  assert.throws(() => toRgba('12px', parse), /not a colour: "12px"/);
});
