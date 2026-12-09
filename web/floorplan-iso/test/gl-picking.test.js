// The parts of picking that need no graphics card: a reference number's
// colour, the matrix that puts one pixel over the whole target, and the
// calls the one-pixel target makes.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createPicker, decodeRef, encodeRef, multiply, pickMatrix } from '../js/gl/picking.js';
import { FACE_VERTEX, PICK_FRAGMENT, PICK_VERTEX } from '../js/gl/shaders.js';
import { createFakeGl } from './fake-gl.mjs';

// A column-major matrix applied to a clip-space point.
const apply = (m, [x, y, z = 0]) => [
  m[0] * x + m[4] * y + m[8] * z + m[12],
  m[1] * x + m[5] * y + m[9] * z + m[13],
  m[2] * x + m[6] * y + m[10] * z + m[14],
];

test('a reference survives its colour', () => {
  for (const ref of [0, 1, 255, 256, 65536, 16777215]) {
    const bytes = encodeRef(ref);
    assert.equal(bytes.length, 3);
    for (const byte of bytes) assert.ok(Number.isInteger(byte) && byte >= 0 && byte <= 255, `${ref}: ${bytes}`);
    assert.equal(decodeRef(...bytes), ref);
  }
  // Low byte first, which is the order the pick shader writes them in.
  assert.deepEqual(encodeRef(1), [1, 0, 0]);
  assert.deepEqual(encodeRef(256), [0, 1, 0]);
  assert.deepEqual(encodeRef(65536), [0, 0, 1]);
  assert.deepEqual(encodeRef(16777215), [255, 255, 255]);
  assert.match(PICK_FRAGMENT, /float\(vRef & 255u\), float\(\(vRef >> 8\) & 255u\), float\(\(vRef >> 16\) & 255u\), 255\.0\) \/ 255\.0/);
});

test('the pick matrix centres one pixel', () => {
  // A 4 by 2 buffer and its top-left pixel, which covers x from -1 to -0.5
  // and y from 0 to 1 in clip space.
  const m = pickMatrix(0, 0, 4, 2);
  assert.ok(m instanceof Float32Array);
  assert.equal(m.length, 16);
  assert.deepEqual(apply(m, [-0.75, 0.5]), [0, 0, 0]);
  assert.deepEqual(apply(m, [-1, 1]), [-1, 1, 0]);
  assert.deepEqual(apply(m, [-0.5, 1]), [1, 1, 0]);
  assert.deepEqual(apply(m, [-1, 0]), [-1, -1, 0]);
  assert.deepEqual(apply(m, [-0.5, 0]), [1, -1, 0]);
  // Depth passes through untouched.
  assert.deepEqual(apply(m, [-0.75, 0.5, 0.25]), [0, 0, 0.25]);

  // Rows count from the top: the bottom-right pixel is the last of both.
  const last = pickMatrix(3, 1, 4, 2);
  assert.deepEqual(apply(last, [0.75, -0.5]), [0, 0, 0]);
  assert.deepEqual(apply(last, [1, -1]), [1, -1, 0]);
  assert.deepEqual(apply(last, [0.5, 0]), [-1, 1, 0]);
  // The neighbouring pixel's centre lies a whole target away.
  assert.deepEqual(apply(m, [-0.25, 0.5]), [2, 0, 0]);
  assert.deepEqual(apply(m, [-0.75, -0.5]), [0, -2, 0]);
});

test('the pick matrix is applied after the frame matrix', () => {
  // A frame matrix that moves and scales, so the order of the two shows.
  const frame = new Float32Array([0.5, 0, 0, 0, 0, 0.25, 0, 0, 0, 0, 1, 0, -0.5, 0.25, 0, 1]);
  const both = multiply(pickMatrix(0, 0, 4, 2), frame);
  // The point (-0.5, 1) lands on (-0.75, 0.5) in the frame, the pixel's centre.
  assert.deepEqual(apply(frame, [-0.5, 1]), [-0.75, 0.5, 0]);
  assert.deepEqual(apply(both, [-0.5, 1]), [0, 0, 0]);
  assert.ok(both instanceof Float32Array);
});

test('the pick target is one pixel, read once and handed back', () => {
  const gl = createFakeGl();
  gl.canvas.width = 640;
  gl.canvas.height = 480;
  const picker = createPicker(gl);
  const named = (from, ...names) => gl.calls.slice(from).filter((call) => names.includes(call.name));
  assert.deepEqual(named(0, 'renderbufferStorage').map((call) => call.args),
    [[gl.RENDERBUFFER, gl.RGBA8, 1, 1], [gl.RENDERBUFFER, gl.DEPTH_COMPONENT16, 1, 1]]);
  assert.deepEqual(named(0, 'framebufferRenderbuffer').map((call) => call.args[1]), [gl.COLOR_ATTACHMENT0, gl.DEPTH_ATTACHMENT]);
  assert.equal(named(0, 'renderbufferStorageMultisample').length, 0);
  assert.deepEqual(named(0, 'bindFramebuffer').at(-1).args, [gl.FRAMEBUFFER, null]);

  const from = gl.calls.length;
  gl.readPixels = (...args) => {
    gl.calls.push({ name: 'readPixels', args });
    args[6].set([7, 2, 1, 255]);
  };
  const pixel = picker.read(() => gl.drawElements('the draw'));
  assert.deepEqual([...pixel], [7, 2, 1, 255]);
  assert.deepEqual(gl.calls.slice(from).map((call) => call.name),
    ['bindFramebuffer', 'viewport', 'clearColor', 'clearDepth', 'clear', 'drawElements', 'readPixels', 'bindFramebuffer', 'viewport']);
  const [bind, small, colour, depth, clear, , read, unbind, whole] = gl.calls.slice(from);
  assert.deepEqual(bind.args, [gl.FRAMEBUFFER, picker.framebuffer]);
  assert.deepEqual(small.args, [0, 0, 1, 1]);
  assert.deepEqual(colour.args, [0, 0, 0, 0]);
  assert.deepEqual(depth.args, [1]);
  assert.deepEqual(clear.args, [gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT]);
  assert.deepEqual(read.args.slice(0, 6), [0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE]);
  assert.deepEqual(unbind.args, [gl.FRAMEBUFFER, null]);
  assert.deepEqual(whole.args, [0, 0, 640, 480]);

  const before = gl.calls.length;
  picker.destroy();
  assert.deepEqual(gl.calls.slice(before).map((call) => call.name), ['deleteFramebuffer', 'deleteRenderbuffer', 'deleteRenderbuffer']);
});

test('the pick shader places a vertex as the block shader does', () => {
  // The lines that decide where a vertex goes and whether it shows are the
  // block shader's, letter for letter; only the screen offset is left out.
  for (const line of [
    'visible = blockSpan(aSpan, aDelay, aKind, aRef, drawn);',
    'gl_Position = vec4(2.0, 2.0, 2.0, 1.0);',
    'gl_Position = uMatrix * vec4(aPos, aTop == 1u ? drawn.y : drawn.x, 1.0);',
    'dot(aNormal, uToViewer) <= 1e-6',
  ]) assert.ok(PICK_VERTEX.includes(line) && FACE_VERTEX.includes(line), line);
  assert.ok(!PICK_VERTEX.includes('uScreenOffset'));
  assert.match(PICK_VERTEX, /flat out uint vRef;/);
  assert.match(PICK_FRAGMENT, /flat in uint vRef;/);
});
