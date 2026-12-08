// CSS colours as the numbers a shader takes. The skins are CSS tokens, so
// the page's own colour parser reads them; passing it in keeps this module
// free of the page, and Node tests give one of their own.

import { isZone, spaceFill } from '../spaces.js';
import { COLOURS } from './buffers.js';
import { SHADOW_COPIES } from './ground.js';

// toRgba returns [r, g, b, a], each 0..1 and not premultiplied. A token that
// is no colour throws: drawn as black or as nothing it would look like a
// skin, and the mistake would go unseen.
export function toRgba(cssColour, parse = globalThis.d3.color) {
  const parsed = parse(cssColour);
  if (!parsed) throw new Error(`not a colour: ${JSON.stringify(cssColour)}`);
  const { r, g, b, opacity } = parsed.rgb();
  return [r / 255, g / 255, b / 255, opacity];
}

// What a side face's red, green and blue are multiplied by. It is the SVG
// renderer's shade: the same steps of 1/50, and 0.7 to that power is what the
// page's colour library does for darker(k). nxScreen is the side's normal
// along the screen's x axis; the light comes from the viewer's right.
export function shadeFactor(nxScreen, shadeMin, shadeMax) {
  const k = Math.round((shadeMin + (shadeMax - shadeMin) * (1 - (nxScreen + 1) / 2)) * 50) / 50;
  return 0.7 ** k;
}

// The void floor is the slab's colour darkened by this much, as the SVG
// renderer draws it.
const VOID_DARKER = 1.2;

// Colours to a row of the table's texture; the shader's index arithmetic
// uses the same number.
export const COLOUR_ROW = 256;

// colourTable is every colour the ground and the blocks are drawn in, as
// RGBA bytes, not premultiplied: the fixed COLOURS in order, then one per
// room. A skin or theme change rewrites this and nothing else. A colour the
// palette lacks throws; a default would paint a wrong skin unnoticed.
export function colourTable(palette, rooms, { parse = globalThis.d3.color, mix = mixWithPage } = {}) {
  const rgba = (name, css) => {
    if (typeof css !== 'string' || !css || !parse(css)) throw new Error(`no colour for ${name}`);
    return toRgba(css, parse);
  };
  const number = (name, value) => {
    if (!Number.isFinite(value)) throw new Error(`no colour for ${name}`);
    return value;
  };
  // A palette without its zone or floor colours is missing colours, not broken.
  const full = { ...palette, zone: palette.zone ?? {}, floor: palette.floor ?? {} };
  const special = {
    glass: () => [...rgba('glass', full.glass).slice(0, 3), number('glass', full.glassOpacity)],
    plinthVoid: () => rgba('plinthVoid', full.plinth).map((v, i) => (i < 3 ? v * 0.7 ** VOID_DARKER : v)),
    floorTile: () => rgba('floorTile', full.floor.tile),
    // Each copy's share, so that all of them over one another are as dark as
    // the skin asks.
    shadow: () => [0, 0, 0, 1 - (1 - number('shadow', full.shadowOpacity)) ** (1 / SHADOW_COPIES)],
  };
  const rows = Math.ceil((COLOURS.length + rooms.length) / COLOUR_ROW);
  const table = new Uint8Array(rows * COLOUR_ROW * 4);
  const put = (index, colour) => colour.forEach((v, i) => { table[index * 4 + i] = Math.round(v * 255); });
  COLOURS.forEach((name, index) => put(index, special[name] ? special[name]() : rgba(name, full[name])));
  rooms.forEach((room, i) => {
    const name = `room ${room.id}`;
    // A mix of a colour that is missing would still come out as some colour.
    const mixKnown = (a, b, t) => { rgba(name, a); rgba(name, b); return mix(a, b, t); };
    const [r, g, b] = rgba(name, spaceFill(room, full, mixKnown));
    put(COLOURS.length + i, [r, g, b, isZone(room) ? number(name, full.zoneTint) : 1]);
  });
  return table;
}

function mixWithPage(a, b, t) {
  return globalThis.d3.interpolateRgb(a, b)(t);
}
