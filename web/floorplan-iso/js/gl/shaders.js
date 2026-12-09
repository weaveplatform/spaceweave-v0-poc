// GLSL ES 3.00 sources. They are strings in a module, not files, because the
// site has no build step to inline them and a fetch per shader would delay
// the first picture.

import { ENDS, KIND } from './buffers.js';
import { COLOUR_ROW } from './colours.js';

// The state texture holds one byte per reference number, this many to a row.
// A row per thousand references keeps it within every card's texture width.
export const STATE_WIDTH = 1024;

// Bits of a state byte. CUT is set on a wall; the others on a furniture
// item: selected in the layout editor, a desk the pointer or the focus is
// on, the selected desk. One byte marks a whole item, because all of an
// item's blocks carry its reference number.
export const STATE = Object.freeze({ CUT: 1, SELECTED: 2, DESK_HOVER: 4, DESK_SELECTED: 8 });

// How far a highlighted desk's colour goes toward the accent colour, and how
// wide its accent outline is in CSS pixels. The numbers are the SVG
// renderer's, in desks.js and in the stylesheet's .solids path.desk-hovered
// and .desk-selected rules, and must be changed with them.
const DESK_MIX = Object.freeze({ hover: '0.35', selected: '0.55' });
const DESK_OUTLINE = Object.freeze({ hover: '1.5', selected: '2.0' });

// The sketch skin's pencil hatching, in the picture's own units (CSS pixels
// before the zoom). The numbers are the SVG renderer's two patterns and must
// be changed with them: lines turned by `angle` degrees, one every `spacing`
// units, at `opacity`. `width` is what a pattern paints of its line, which
// is half the stroke: the line lies on the tile's edge and the half outside
// the tile is cut off. A side face whose normal points to the screen's left
// takes the dark set, as there.
export const HATCH = Object.freeze({
  angle: 55,
  light: Object.freeze({ spacing: 6, width: 0.35, opacity: 0.35 }),
  dark: Object.freeze({ spacing: 3.5, width: 0.4, opacity: 0.55 }),
});
const float = (value) => (Number.isInteger(value) ? `${value}.0` : String(value));
const HATCH_AXIS = [Math.cos, Math.sin].map((of) => of((HATCH.angle * Math.PI) / 180).toFixed(9)).join(', ');
const hatchOf = (name) => `(dark ? ${float(HATCH.dark[name])} : ${float(HATCH.light[name])})`;

// The block vertex attributes in location order: name, GLSL type, component
// count, component type as a WebGL constant name, and how the bytes are read
// ('float', 'normalised' or 'integer'). The declarations below and the
// renderer's attribute pointers are both made from this list, so a location
// cannot mean one thing to the shader and another to the buffer.
export const FACE_ATTRIBUTES = Object.freeze([
  ['aPos', 'vec2', 2, 'FLOAT', 'float'],
  ['aSpan', 'vec2', 2, 'FLOAT', 'float'],
  ['aDelay', 'float', 1, 'FLOAT', 'float'],
  ['aRef', 'uint', 1, 'UNSIGNED_INT', 'integer'],
  ['aNormal', 'vec2', 2, 'SHORT', 'normalised'],
  ['aColour', 'uint', 1, 'UNSIGNED_SHORT', 'integer'],
  ['aTop', 'uint', 1, 'UNSIGNED_BYTE', 'integer'],
  ['aKind', 'uint', 1, 'UNSIGNED_BYTE', 'integer'],
]);

const declarations = (attributes) => attributes
  .map(([name, type], location) => `layout(location = ${location}) in ${type} ${name};`).join('\n');

// What shaderSpan in span.js computes, for every program that places block
// vertices. The cubic is frame.js's growth; 0.22 and 0.002 are its numbers.
export const SPAN_GLSL = `
uniform float uWallHeight;
uniform float uCutHeight;
uniform float uBuild;
uniform highp usampler2D uState;

uint stateOf(uint ref) {
  return texelFetch(uState, ivec2(ref % ${STATE_WIDTH}u, ref / ${STATE_WIDTH}u), 0).r;
}

bool blockSpan(vec2 span, float delay, uint kind, uint ref, out vec2 drawn) {
  float z0 = span.x;
  float z1 = span.y;
  if ((kind & ${KIND.WALL}u) != 0u) {
    z0 = min(z0, uWallHeight);
    z1 = min(z1, uWallHeight);
  } else if ((kind & ${KIND.LEAF}u) != 0u) {
    z0 = min(z0, 0.96 * uWallHeight);
    z1 = min(z1, 0.96 * uWallHeight);
  }
  if ((stateOf(ref) & ${STATE.CUT}u) != 0u) z1 = min(z1, uCutHeight);
  float t = clamp((uBuild - delay) / 0.22, 0.0, 1.0);
  float u = t - 1.0;
  float g = u * u * u + 1.0;
  drawn = vec2(z0, z1) * g;
  return z1 > z0 && g >= 0.002;
}
`;

// A vertex that is not drawn is sent outside clip space, which removes every
// triangle it belongs to: the four vertices of a side share its normal and
// the vertices of a block share its heights, so a face goes whole or not at
// all. The side test is projectPrism's, so the sides that show are the ones
// the SVG renderer shows.
//
// The colour is looked up and shaded here, once a vertex, and handed on
// flat: every vertex of a face has the face's colour and normal, so nothing
// about it varies across the face. The shading is shadeFactor in colours.js,
// with uTurn (the cosine and sine of the view angle) turning the plan normal
// to the screen and uShade the skin's range.
//
// The ground's vertices take their heights as written. uScreenOffset moves
// the whole draw across the screen, in screen metres, which is how the
// shadow's copies are spread; uMetre is one screen metre in clip space.
//
// With uRoomTint above zero the draw is the highlighted room's tint: every
// vertex is the accent colour at that opacity, whatever its own colour, and
// carries no tile grid. A block's state byte goes on to the fragment shader,
// which recolours a marked item; the ground has none to recolour.
//
// A hatched side face says so in vHatch (1 light, 2 dark, 0 none) when the
// skin hatches, and every vertex carries its place in the picture's own
// units in vPicture: uPicture is the view's projection without the zoom, so
// the hatching is fixed to the floor and grows with the zoom as the SVG
// renderer's patterns do.
export const FACE_VERTEX = `#version 300 es
${declarations(FACE_ATTRIBUTES)}
uniform mat4 uMatrix;
uniform vec2 uToViewer;
uniform vec2 uMetre;
uniform vec2 uScreenOffset;
uniform vec2 uTurn;
uniform vec2 uShade;
uniform highp sampler2D uColours;
uniform vec3 uAccent;
uniform float uRoomTint;
uniform mat4x2 uPicture;
uniform float uHatch;
flat out vec4 vColour;
flat out vec2 vOrigin;
flat out float vTile;
flat out uint vState;
flat out float vHatch;
out vec2 vPlan;
out vec2 vPicture;
${SPAN_GLSL}
void main() {
  vec2 drawn;
  bool visible;
  bool tile = (aKind & ${KIND.TILE}u) != 0u;
  vState = 0u;
  if ((aKind & ${KIND.GROUND}u) != 0u) {
    drawn = tile ? vec2(0.0) : aSpan;
    visible = true;
  } else {
    visible = blockSpan(aSpan, aDelay, aKind, aRef, drawn);
    vState = stateOf(aRef);
  }
  bool side = aNormal != vec2(0.0);
  if (side && dot(aNormal, uToViewer) <= 1e-6) visible = false;
  vHatch = 0.0;
  vPicture = vec2(0.0);
  vec4 tint = texelFetch(uColours, ivec2(int(aColour % ${COLOUR_ROW}u), int(aColour / ${COLOUR_ROW}u)), 0);
  if (side) {
    float nx = aNormal.x * uTurn.x - aNormal.y * uTurn.y;
    float k = floor((uShade.x + (uShade.y - uShade.x) * (1.0 - (nx + 1.0) / 2.0)) * 50.0 + 0.5) / 50.0;
    tint.rgb *= pow(0.7, k);
    if (uHatch > 0.5 && (aKind & ${KIND.HATCH}u) != 0u) vHatch = nx < 0.0 ? 2.0 : 1.0;
  }
  bool roomTint = uRoomTint > 0.0;
  vColour = roomTint ? vec4(uAccent, uRoomTint) : tint;
  vOrigin = aSpan;
  vTile = tile && !roomTint ? 1.0 : 0.0;
  vPlan = aPos;
  if (!visible) {
    gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
    return;
  }
  gl_Position = uMatrix * vec4(aPos, aTop == 1u ? drawn.y : drawn.x, 1.0);
  gl_Position.xy += uScreenOffset * uMetre;
  vPicture = uPicture * vec4(aPos, aTop == 1u ? drawn.y : drawn.x, 1.0);
}
`;

// The tile grid is worked out per pixel instead of drawn as lines: a tiled
// fragment is tinted with uTileLine where its plan position is within half
// a line's width of a multiple of 0.3 m from the floor's grid origin. The
// distance is turned to device pixels with the position's screen
// derivatives, so the line is uTileWidth device pixels wide at every zoom
// and angle. Its strength at a pixel is how much of that pixel the line
// covers, which is what the SVG's thin stroke comes out as. The colour goes
// out premultiplied, as the canvas is composited.
//
// A marked item is recoloured after its shading, as the SVG renderer
// recolours a shaded fill. A highlighted desk is mixed toward the accent
// colour, and that wins over the editor's selection, as the desk
// highlight's style wins over the fill attribute there. A selected item
// takes selectedFill's arithmetic: brightness, clamp, saturation, clamp,
// with the two numbers in uSelected. The saturation matrix's rows are the
// grey of the colour plus its distance from that grey, times the
// saturation, which is the form written here.
//
// The hatching is worked out per pixel too, where the SVG renderer lays a
// second, patterned path over the face: it costs no geometry, so it stays
// on while the picture moves. u is the fragment's distance across the lines.
// Its strength is the share of the pixel's width (uHatchPixel, one device
// pixel in the picture's units) that lies on a line, which is exact at any
// zoom: far out, where a pixel spans several lines, it comes to their
// average and does not flicker. The pixel's span is first brought to within
// one spacing of zero, so the sum is of small numbers and a pixel that
// touches no line gets exactly nothing. It goes on after any recolouring, as
// the patterned path lies over the fill. With uHatchOnly the picture is
// replaced by where the hatching falls, opaque white on nothing, for a
// trial to read; faces without any still write depth and so still hide what
// is behind them.
export const FACE_FRAGMENT = `#version 300 es
// Not mediump: the plan position is metres with millimetres that matter.
precision highp float;
uniform vec4 uTileLine;
uniform float uTileWidth;
uniform vec3 uAccent;
uniform vec2 uSelected;
uniform vec3 uHatchColour;
uniform float uHatchPixel;
uniform float uHatchOnly;
flat in vec4 vColour;
flat in vec2 vOrigin;
flat in float vTile;
flat in uint vState;
flat in float vHatch;
in vec2 vPlan;
in vec2 vPicture;
out vec4 colour;
// How much of the stretch from 0 to t lies on a line.
float inked(float t, float spacing, float width) {
  float lines = floor(t / spacing);
  return lines * width + min(t - lines * spacing, width);
}
void main() {
  vec4 tint = vColour;
  if (vTile > 0.5) {
    vec2 tiles = (vPlan - vOrigin) / 0.3;
    // The length of each coordinate's screen gradient, not fwidth: that sum
    // is up to 1.4 times too long on a slanted line and would fatten it.
    vec2 across = dFdx(tiles);
    vec2 down = dFdy(tiles);
    vec2 away = abs(fract(tiles + 0.5) - 0.5) / max(sqrt(across * across + down * down), 1e-6);
    float cover = clamp(uTileWidth / 2.0 + 0.5 - min(away.x, away.y), 0.0, min(uTileWidth, 1.0));
    tint.rgb = mix(tint.rgb, uTileLine.rgb, uTileLine.a * cover);
  }
  if ((vState & ${STATE.DESK_SELECTED}u) != 0u) {
    tint.rgb = mix(tint.rgb, uAccent, ${DESK_MIX.selected});
  } else if ((vState & ${STATE.DESK_HOVER}u) != 0u) {
    tint.rgb = mix(tint.rgb, uAccent, ${DESK_MIX.hover});
  } else if ((vState & ${STATE.SELECTED}u) != 0u) {
    vec3 lit = min(tint.rgb * uSelected.x, 1.0);
    float grey = dot(lit, vec3(0.213, 0.715, 0.072));
    tint.rgb = clamp(grey + (lit - grey) * uSelected.y, 0.0, 1.0);
  }
  float hatch = 0.0;
  if (vHatch > 0.5) {
    bool dark = vHatch > 1.5;
    float spacing = ${hatchOf('spacing')};
    float width = ${hatchOf('width')};
    float start = dot(vPicture, vec2(${HATCH_AXIS})) - uHatchPixel / 2.0;
    start -= floor(start / spacing) * spacing;
    hatch = (inked(start + uHatchPixel, spacing, width) - inked(start, spacing, width)) / uHatchPixel;
    tint.rgb = mix(tint.rgb, uHatchColour, hatch * ${hatchOf('opacity')});
  }
  if (uHatchOnly > 0.5) {
    colour = vec4(hatch > 0.0 ? 1.0 : 0.0);
    return;
  }
  colour = vec4(tint.rgb * tint.a, tint.a);
}
`;

// The outline record's attributes in location order, as FACE_ATTRIBUTES. One
// record is one edge, read once per instance.
export const EDGE_ATTRIBUTES = Object.freeze([
  ['aA', 'vec2', 2, 'FLOAT', 'float'],
  ['aB', 'vec2', 2, 'FLOAT', 'float'],
  ['aSpan', 'vec2', 2, 'FLOAT', 'float'],
  ['aDelay', 'float', 1, 'FLOAT', 'float'],
  ['aRef', 'uint', 1, 'UNSIGNED_INT', 'integer'],
  ['aNormalA', 'vec2', 2, 'SHORT', 'normalised'],
  ['aNormalB', 'vec2', 2, 'SHORT', 'normalised'],
  ['aEnds', 'uint', 1, 'UNSIGNED_BYTE', 'integer'],
  ['aKind', 'uint', 1, 'UNSIGNED_BYTE', 'integer'],
  ['aColour', 'uint', 1, 'UNSIGNED_SHORT', 'integer'],
]);

// An outline is a quad laid along the edge on screen, because a line
// primitive is one pixel wide whatever width is asked for. Its four corners
// come from gl_VertexID (bit 1 picks the end, bit 0 the side), so the only
// buffer is the records. The width is in device pixels and the quad is built
// after projection, so zoom does not reach it, and a vertical edge, whose
// ends are one point in plan, still has a direction.
//
// An edge shows when its block does and one of the sides it borders faces
// the viewer (the side test is the face shader's); a top edge always shows.
// A back edge would be covered by its own block anyway, but glazing writes
// no depth and its back edges would show through.
//
// The quad is wider and longer than the line by a pixel each way, so the
// fragment shader has room to fade the line out. There is no depth bias
// here: the faces are pushed back instead, and two biases would disagree at
// steep angles.
//
// The ground's records take their heights as written, and uScreenOffset and
// uMetre are the face shader's. vDash is how far along the edge a fragment
// is, in CSS pixels from end A, for the dashed outline: CSS pixels, so the
// dashes are as long on a dense display as the SVG's.
//
// With uAccentOnly set the draw is the accent outline of highlighted desks:
// a record whose item is neither hovered nor selected as a desk is not
// drawn at all, and the others take their width from the state byte, not
// from uEdgeWidth, so one draw outlines a hovered desk and a selected one
// at their two widths. vWidth is the width the fragment shader fades by.
export const EDGE_VERTEX = `#version 300 es
${declarations(EDGE_ATTRIBUTES)}
uniform mat4 uMatrix;
uniform vec2 uToViewer;
uniform vec2 uMetre;
uniform vec2 uScreenOffset;
uniform vec2 uViewport;
uniform float uEdgeWidth;
uniform float uPixelRatio;
uniform float uAccentOnly;
out vec2 vAt;
out float vDash;
flat out float vLength;
flat out float vWidth;
${SPAN_GLSL}
void main() {
  vec2 drawn;
  bool visible;
  if ((aKind & ${KIND.GROUND}u) != 0u) {
    drawn = aSpan;
    visible = true;
  } else {
    visible = blockSpan(aSpan, aDelay, aKind, aRef, drawn);
  }
  if ((aEnds & ${ENDS.ALWAYS}u) == 0u && dot(aNormalA, uToViewer) <= 1e-6 && dot(aNormalB, uToViewer) <= 1e-6) {
    visible = false;
  }
  vec4 a = uMatrix * vec4(aA, (aEnds & ${ENDS.A_TOP}u) != 0u ? drawn.y : drawn.x, 1.0);
  vec4 b = uMatrix * vec4(aB, (aEnds & ${ENDS.B_TOP}u) != 0u ? drawn.y : drawn.x, 1.0);
  a.xy += uScreenOffset * uMetre;
  b.xy += uScreenOffset * uMetre;
  // The projection has no perspective, so clip space is the screen already.
  vec2 pa = a.xy * 0.5 * uViewport;
  vec2 pb = b.xy * 0.5 * uViewport;
  float len = distance(pa, pb);
  // An edge seen end on (a vertical one from directly above) is a dot with
  // no direction to build along.
  if (len < 1e-3) visible = false;
  float width = uEdgeWidth;
  if (uAccentOnly > 0.5) {
    uint state = stateOf(aRef);
    if ((state & ${STATE.DESK_HOVER | STATE.DESK_SELECTED}u) == 0u) visible = false;
    width = ((state & ${STATE.DESK_SELECTED}u) != 0u ? ${DESK_OUTLINE.selected} : ${DESK_OUTLINE.hover}) * uPixelRatio;
  }
  vAt = vec2(0.0);
  vDash = 0.0;
  vLength = 0.0;
  vWidth = width;
  if (!visible) {
    gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
    return;
  }
  vec2 along = (pb - pa) / len;
  vec2 across = vec2(-along.y, along.x);
  float reach = max(width, 1.0) / 2.0 + 1.0;
  bool atB = (gl_VertexID & 2) != 0;
  float side = (gl_VertexID & 1) != 0 ? reach : -reach;
  float past = atB ? reach : -reach;
  vec2 p = (atB ? pb : pa) + along * past + across * side;
  vAt = vec2((atB ? len : 0.0) + past, side);
  vDash = vAt.x / uPixelRatio;
  vLength = len;
  gl_Position = vec4(p / (0.5 * uViewport), atB ? b.z : a.z, 1.0);
}
`;

// The line's alpha falls from full to nothing over one pixel at its border,
// which is the anti-aliasing. A width under a pixel is drawn one pixel wide
// and fainter, as a thin stroke comes out of the SVG renderer. The distance
// is to the edge's segment, not to its endless line, so the pixel the quad
// runs past each end fades as the sides do instead of sticking out of a
// corner. The colour is premultiplied, as the canvas is composited.
//
// With uDash set the line is five CSS pixels on and four off, counted from
// end A: the zones' 5 4 dash. The pixel the quad runs before end A counts as
// off, so a dashed edge starts square, as a stroke's dash does.
//
// An accent outline is the accent colour at full strength.
export const EDGE_FRAGMENT = `#version 300 es
// Not mediump: vAt.x runs the edge's whole length in pixels, and where
// mediump is 16 bits a long wall's far end would lose the fractions the
// fade is made of.
precision highp float;
uniform vec4 uEdgeColour;
uniform vec3 uAccent;
uniform float uAccentOnly;
uniform float uDash;
in vec2 vAt;
in float vDash;
flat in float vLength;
flat in float vWidth;
out vec4 colour;
void main() {
  vec4 ink = uAccentOnly > 0.5 ? vec4(uAccent, 1.0) : uEdgeColour;
  float beyond = max(max(-vAt.x, vAt.x - vLength), 0.0);
  float distanceFromCentreLine = length(vec2(beyond, vAt.y));
  float alpha = ink.a * min(vWidth, 1.0)
    * clamp(max(vWidth, 1.0) / 2.0 + 0.5 - distanceFromCentreLine, 0.0, 1.0);
  if (uDash > 0.5 && mod(vDash, 9.0) >= 5.0) alpha = 0.0;
  colour = vec4(ink.rgb * alpha, alpha);
}
`;

// The pick program draws each vertex where the block program draws it and
// hides it by the same rules, so what a pick finds at a pixel is what the
// picture shows there; the two main functions must be changed together. It
// leaves out everything about colour and writes the vertex's reference
// number instead, as encodeRef in picking.js lays it out: low byte in red.
// The number is flat, and the program is drawn without blending, so a pixel
// holds one whole number and never a mixture of two.
export const PICK_VERTEX = `#version 300 es
${declarations(FACE_ATTRIBUTES)}
uniform mat4 uMatrix;
uniform vec2 uToViewer;
flat out uint vRef;
${SPAN_GLSL}
void main() {
  vec2 drawn;
  bool visible;
  if ((aKind & ${KIND.GROUND}u) != 0u) {
    drawn = (aKind & ${KIND.TILE}u) != 0u ? vec2(0.0) : aSpan;
    visible = true;
  } else {
    visible = blockSpan(aSpan, aDelay, aKind, aRef, drawn);
  }
  if (aNormal != vec2(0.0) && dot(aNormal, uToViewer) <= 1e-6) visible = false;
  vRef = aRef;
  if (!visible) {
    gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
    return;
  }
  gl_Position = uMatrix * vec4(aPos, aTop == 1u ? drawn.y : drawn.x, 1.0);
}
`;

export const PICK_FRAGMENT = `#version 300 es
precision highp float;
flat in uint vRef;
out vec4 colour;
void main() {
  colour = vec4(float(vRef & 255u), float((vRef >> 8) & 255u), float((vRef >> 16) & 255u), 255.0) / 255.0;
}
`;
