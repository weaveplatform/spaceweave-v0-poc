// Skin tokens as shader numbers, with the fixture's parser so the test
// needs no browser.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { COLOURS } from '../js/gl/buffers.js';
import { COLOUR_ROW, colourTable, shadeFactor, toRgba } from '../js/gl/colours.js';
import { SHADOW_COPIES } from '../js/gl/ground.js';
import { FACE_VERTEX } from '../js/gl/shaders.js';
import { makeView } from '../js/projection.js';
import { DEFAULT_SKIN, SKINS } from '../js/skins.js';
import { PALETTE, mixColour as mix, parseColour as parse } from './gl-fixture.mjs';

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

// Each skin's shading range, read from the stylesheet the page reads it from.
const css = readFileSync(new URL('../styles.css', import.meta.url), 'utf8');
function shadingOf(skin) {
  const selector = skin === DEFAULT_SKIN ? ':root' : `.stage-wrap[data-skin="${skin}"]`;
  const at = css.indexOf(`${selector} {`);
  assert.ok(at >= 0, `no rule for ${selector}`);
  const body = css.slice(at, css.indexOf('\n}', at));
  const token = (name) => Number(new RegExp(`--${name}:\\s*([0-9.]+)`).exec(body)[1]);
  return [token('shade-min'), token('shade-max')];
}

test('side shading is 0.7 to the power the SVG renderer uses', () => {
  const view = makeView({ theta: -30, phi: 55 });
  const turn = (view.theta * Math.PI) / 180;
  assert.equal(SKINS.length, 6);
  for (const { id } of SKINS) {
    const [shadeMin, shadeMax] = shadingOf(id);
    assert.ok(Number.isFinite(shadeMin) && shadeMax > shadeMin, id);
    for (const degrees of [0, 90, 180, 270]) {
      // A plan normal that ends up at this angle to the light on screen.
      const angle = (degrees * Math.PI) / 180 + turn;
      const normal = [Math.cos(angle), -Math.sin(angle)];
      const nx = view.screenNormalX(...normal);
      assert.ok(Math.abs(nx - Math.cos((degrees * Math.PI) / 180)) < 1e-12);
      // The SVG renderer's shade, written out: its k, and what darker(k)
      // does to a channel before it is rounded to a byte.
      const k = Math.round((shadeMin + (shadeMax - shadeMin) * (1 - (nx + 1) / 2)) * 50) / 50;
      const factor = shadeFactor(nx, shadeMin, shadeMax);
      assert.equal(factor, 0.7 ** k, `${id} at ${degrees}`);
      for (const channel of [0, 37, 128, 233, 255]) assert.equal(Math.round(channel * factor), Math.round(channel * 0.7 ** k));
    }
    // Towards the light a side is darkened by the range's low end, away from
    // it by the high end, in steps of a fiftieth.
    const step = (v) => Math.round(v * 50) / 50;
    assert.equal(shadeFactor(1, shadeMin, shadeMax), 0.7 ** step(shadeMin));
    assert.equal(shadeFactor(-1, shadeMin, shadeMax), 0.7 ** step(shadeMax));
    assert.equal(shadeFactor(0, shadeMin, shadeMax), 0.7 ** step((shadeMin + shadeMax) / 2));
  }
  // The shader has the same steps and the same base.
  assert.ok(FACE_VERTEX.includes('* 50.0 + 0.5) / 50.0'));
  assert.ok(FACE_VERTEX.includes('pow(0.7, k)'));
});

const ROOMS = [
  { id: 'a', zone: 'work', floor: 'wood' },
  { id: 'b', zone: 'service', floor: 'tile' },
  { id: 'c', zone: 'meet', floor: 'carpet' },
  { id: 'd', kind: 'zone', zone: 'social', floor: 'wood' },
];

test('the colour table follows the palette and the rooms', () => {
  const palette = { ...PALETTE, shadowOpacity: 0.22 };
  const table = colourTable(palette, ROOMS, { parse, mix });
  assert.ok(table instanceof Uint8Array);
  assert.equal(table.length, COLOUR_ROW * 4, 'one texture row');
  assert.equal(COLOURS.length, 21);
  const at = (index) => [...table.subarray(index * 4, index * 4 + 4)];
  const bytes = (css) => toRgba(css, parse).map((v) => Math.round(v * 255));
  const row = (name) => at(COLOURS.indexOf(name));

  // Every material is its token, opaque; no two of the fixture's are alike.
  const plain = COLOURS.filter((name) => !['glass', 'plinthVoid', 'floorTile', 'shadow'].includes(name));
  for (const name of plain) assert.deepEqual(row(name), bytes(palette[name]), name);
  assert.equal(new Set(plain.map((name) => row(name).join())).size, plain.length);
  assert.deepEqual(row('wallCap'), bytes(palette.wallCap));
  assert.notDeepEqual(row('wallCap'), row('wall'));

  assert.deepEqual(row('glass'), [...bytes(palette.glass).slice(0, 3), Math.round(0.38 * 255)]);
  assert.deepEqual(row('plinthVoid'), [...bytes(palette.plinth).slice(0, 3).map((v) => Math.round(v * 0.7 ** 1.2)), 255]);
  assert.deepEqual(row('floorTile'), bytes(palette.floor.tile));
  // Sixteen copies over one another come to the skin's shadow opacity.
  const copy = 1 - (1 - 0.22) ** (1 / SHADOW_COPIES);
  assert.deepEqual(row('shadow'), [0, 0, 0, Math.round(copy * 255)]);
  assert.ok(Math.abs(1 - (1 - copy) ** SHADOW_COPIES - 0.22) < 1e-12);

  // Rooms follow the fixed colours, in the rooms' order.
  assert.deepEqual(at(COLOURS.length), bytes(mix(palette.zone.work, palette.floor.wood, 0.45)));
  assert.deepEqual(at(COLOURS.length + 1), bytes(palette.floor.tile));
  assert.deepEqual(at(COLOURS.length + 2), bytes(palette.zone.meet));
  // A zone is its use's colour, unmixed, with the tint as its alpha.
  assert.deepEqual(at(COLOURS.length + 3), [...bytes(palette.zone.social).slice(0, 3), Math.round(0.65 * 255)]);
  assert.deepEqual(at(COLOURS.length + 4), [0, 0, 0, 0], 'nothing after the last room');

  // A skin without a shadow has a clear one, and a floor with more rooms
  // than a row holds takes another row.
  assert.deepEqual([...colourTable(PALETTE, [], { parse, mix }).subarray(COLOURS.indexOf('shadow') * 4).subarray(0, 4)], [0, 0, 0, 0]);
  const many = Array.from({ length: COLOUR_ROW }, (_, i) => ({ id: `r${i}`, zone: 'work' }));
  const tall = colourTable(PALETTE, many, { parse, mix });
  assert.equal(tall.length, 2 * COLOUR_ROW * 4);
  assert.deepEqual([...tall.subarray((COLOURS.length + COLOUR_ROW - 1) * 4).subarray(0, 4)], bytes(PALETTE.zone.work));
});

test('a missing palette colour is an error', () => {
  const table = (palette, rooms = ROOMS) => colourTable(palette, rooms, { parse, mix });
  const without = (name) => Object.fromEntries(Object.entries(PALETTE).filter(([key]) => key !== name));
  assert.throws(() => table(without('wood')), { message: 'no colour for wood' });
  assert.throws(() => table({ ...PALETTE, wallCap: '' }), { message: 'no colour for wallCap' });
  assert.throws(() => table({ ...PALETTE, steel: '12px' }), { message: 'no colour for steel' });
  assert.throws(() => table(without('plinth')), { message: 'no colour for plinth' });
  assert.throws(() => table(without('glassOpacity')), { message: 'no colour for glass' });
  assert.throws(() => table(without('shadowOpacity')), { message: 'no colour for shadow' });
  assert.throws(() => table(without('floor')), { message: 'no colour for floorTile' });
  assert.throws(() => table({ ...PALETTE, floor: { tile: PALETTE.floor.tile } }), { message: 'no colour for room a' });
  assert.throws(() => table({ ...PALETTE, zone: { ...PALETTE.zone, meet: undefined } }), { message: 'no colour for room c' });
  assert.throws(() => table(without('zone')), { message: 'no colour for room a' });
  assert.throws(() => table(without('zoneTint')), { message: 'no colour for room d' });
  assert.throws(() => table(PALETTE, [{ id: 'x', zone: 'no-such-use' }]), { message: 'no colour for room x' });
  // The whole palette is a table.
  assert.equal(table(PALETTE).length, COLOUR_ROW * 4);
});
