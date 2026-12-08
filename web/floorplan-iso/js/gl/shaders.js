// GLSL ES 3.00 sources. They are strings in a module, not files, because the
// site has no build step to inline them and a fetch per shader would delay
// the first picture.

import { ENDS, KIND } from './buffers.js';

// The state texture holds one byte per reference number, this many to a row.
// A row per thousand references keeps it within every card's texture width.
export const STATE_WIDTH = 1024;

// Bits of a state byte.
export const STATE = Object.freeze({ CUT: 1 });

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
  uint state = texelFetch(uState, ivec2(ref % ${STATE_WIDTH}u, ref / ${STATE_WIDTH}u), 0).r;
  if ((state & ${STATE.CUT}u) != 0u) z1 = min(z1, uCutHeight);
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
export const FACE_VERTEX = `#version 300 es
${declarations(FACE_ATTRIBUTES)}
uniform mat4 uMatrix;
uniform vec2 uToViewer;
flat out vec2 vNormal;
${SPAN_GLSL}
void main() {
  vec2 drawn;
  bool visible = blockSpan(aSpan, aDelay, aKind, aRef, drawn);
  bool side = aNormal != vec2(0.0);
  if (side && dot(aNormal, uToViewer) <= 1e-6) visible = false;
  vNormal = aNormal;
  if (!visible) {
    gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
    return;
  }
  gl_Position = uMatrix * vec4(aPos, aTop == 1u ? drawn.y : drawn.x, 1.0);
}
`;

// Neutral greys until the skins' colours arrive: tops one grey, sides lit
// from the viewer's right as the SVG renderer lights them. uTurn is the
// cosine and sine of the view angle, which turn the plan normal to the
// screen. The colour is premultiplied, as the canvas is composited.
export const FACE_FRAGMENT = `#version 300 es
precision mediump float;
uniform vec2 uTurn;
flat in vec2 vNormal;
out vec4 colour;
void main() {
  float grey = 0.82;
  if (vNormal != vec2(0.0)) {
    float nx = vNormal.x * uTurn.x - vNormal.y * uTurn.y;
    grey = 0.55 + 0.3 * (0.5 + 0.5 * nx);
  }
  colour = vec4(vec3(grey), 1.0);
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
export const EDGE_VERTEX = `#version 300 es
${declarations(EDGE_ATTRIBUTES)}
uniform mat4 uMatrix;
uniform vec2 uToViewer;
uniform vec2 uViewport;
uniform float uEdgeWidth;
out vec2 vAt;
flat out float vLength;
${SPAN_GLSL}
void main() {
  vec2 drawn;
  bool visible = blockSpan(aSpan, aDelay, aKind, aRef, drawn);
  if ((aEnds & ${ENDS.ALWAYS}u) == 0u && dot(aNormalA, uToViewer) <= 1e-6 && dot(aNormalB, uToViewer) <= 1e-6) {
    visible = false;
  }
  vec4 a = uMatrix * vec4(aA, (aEnds & ${ENDS.A_TOP}u) != 0u ? drawn.y : drawn.x, 1.0);
  vec4 b = uMatrix * vec4(aB, (aEnds & ${ENDS.B_TOP}u) != 0u ? drawn.y : drawn.x, 1.0);
  // The projection has no perspective, so clip space is the screen already.
  vec2 pa = a.xy * 0.5 * uViewport;
  vec2 pb = b.xy * 0.5 * uViewport;
  float len = distance(pa, pb);
  // An edge seen end on (a vertical one from directly above) is a dot with
  // no direction to build along.
  if (len < 1e-3) visible = false;
  vAt = vec2(0.0);
  vLength = 0.0;
  if (!visible) {
    gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
    return;
  }
  vec2 along = (pb - pa) / len;
  vec2 across = vec2(-along.y, along.x);
  float reach = max(uEdgeWidth, 1.0) / 2.0 + 1.0;
  bool atB = (gl_VertexID & 2) != 0;
  float side = (gl_VertexID & 1) != 0 ? reach : -reach;
  float past = atB ? reach : -reach;
  vec2 p = (atB ? pb : pa) + along * past + across * side;
  vAt = vec2((atB ? len : 0.0) + past, side);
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
export const EDGE_FRAGMENT = `#version 300 es
// Not mediump: vAt.x runs the edge's whole length in pixels, and where
// mediump is 16 bits a long wall's far end would lose the fractions the
// fade is made of.
precision highp float;
uniform vec4 uEdgeColour;
uniform float uEdgeWidth;
in vec2 vAt;
flat in float vLength;
out vec4 colour;
void main() {
  float beyond = max(max(-vAt.x, vAt.x - vLength), 0.0);
  float distanceFromCentreLine = length(vec2(beyond, vAt.y));
  float alpha = uEdgeColour.a * min(uEdgeWidth, 1.0)
    * clamp(max(uEdgeWidth, 1.0) / 2.0 + 0.5 - distanceFromCentreLine, 0.0, 1.0);
  colour = vec4(uEdgeColour.rgb * alpha, alpha);
}
`;
