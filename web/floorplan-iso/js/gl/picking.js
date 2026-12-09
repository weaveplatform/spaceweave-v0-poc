// Finding what is under the pointer by drawing reference numbers instead of
// colours: the floor is drawn once more into a target one pixel in size,
// placed on the pointer's pixel, and that pixel says which wall, room or
// item is in front there. Nothing is tested against every shape, and the
// answer honours depth exactly as the picture does, because the same
// vertices and the same visibility rules made it.

// A reference number as the three colour bytes it is drawn in, low byte
// first. Three bytes hold 16,777,215 numbers; alpha is left out because a
// blended or premultiplied alpha would change the other three.
export function encodeRef(ref) {
  return [ref & 255, (ref >>> 8) & 255, (ref >>> 16) & 255];
}

export function decodeRef(r, g, b) {
  return r + (g << 8) + (b << 16);
}

// pickMatrix stretches one device pixel of a width by height drawing buffer
// over the whole of clip space, column-major. Multiplied before the frame's
// own matrix, it makes a one-pixel target receive exactly the fragment the
// picture has at that pixel's centre. px counts from the left and py from
// the top, as client coordinates do; clip space's y grows upwards, so the
// row is flipped here and nowhere else.
export function pickMatrix(px, py, width, height) {
  const centreX = (2 * px + 1) / width - 1;
  const centreY = 1 - (2 * py + 1) / height;
  const m = new Float32Array(16);
  m[0] = width;
  m[5] = height;
  m[10] = 1;
  m[15] = 1;
  m[12] = -centreX * width;
  m[13] = -centreY * height;
  return m;
}

// a times b, both column-major: b is applied to a point first. The pick's
// matrix is made here and not in the shader so the pick program places a
// vertex with the very expression the block program uses.
export function multiply(a, b) {
  const m = new Float32Array(16);
  for (let column = 0; column < 4; column++) {
    for (let row = 0; row < 4; row++) {
      let sum = 0;
      for (let k = 0; k < 4; k++) sum += a[k * 4 + row] * b[column * 4 + k];
      m[column * 4 + row] = sum;
    }
  }
  return m;
}

// The one-pixel target. It is never resized and never stale: each read
// draws the floor as it is now. Renderbuffers and not the canvas's own
// buffer, because that one is multisampled and a pixel on an edge would
// average two numbers into a third that belongs to nothing. Sixteen bits of
// depth tell apart blocks a few millimetres from one another on a floor a
// hundred metres across, which is finer than anything a pointer can aim at.
export function createPicker(gl) {
  const framebuffer = gl.createFramebuffer();
  const colour = gl.createRenderbuffer();
  const depth = gl.createRenderbuffer();
  gl.bindRenderbuffer(gl.RENDERBUFFER, colour);
  gl.renderbufferStorage(gl.RENDERBUFFER, gl.RGBA8, 1, 1);
  gl.bindRenderbuffer(gl.RENDERBUFFER, depth);
  gl.renderbufferStorage(gl.RENDERBUFFER, gl.DEPTH_COMPONENT16, 1, 1);
  gl.bindRenderbuffer(gl.RENDERBUFFER, null);
  gl.bindFramebuffer(gl.FRAMEBUFFER, framebuffer);
  gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.RENDERBUFFER, colour);
  gl.framebufferRenderbuffer(gl.FRAMEBUFFER, gl.DEPTH_ATTACHMENT, gl.RENDERBUFFER, depth);
  gl.bindFramebuffer(gl.FRAMEBUFFER, null);
  const pixel = new Uint8Array(4);

  return {
    framebuffer,
    // draw() makes the draw calls; the answer is the pixel's four bytes, in
    // an array that the next read writes over. readPixels waits for the
    // graphics card to finish, so a caller reads once a frame at most.
    read(draw) {
      gl.bindFramebuffer(gl.FRAMEBUFFER, framebuffer);
      gl.viewport(0, 0, 1, 1);
      // Zero is no reference number, so a pixel nothing covers reads as nothing.
      gl.clearColor(0, 0, 0, 0);
      gl.clearDepth(1);
      gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
      draw();
      gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, pixel);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      // The viewport is the context's, not the target's: the picture's next
      // frame would otherwise be drawn into one corner pixel.
      gl.viewport(0, 0, gl.canvas.width, gl.canvas.height);
      return pixel;
    },
    destroy() {
      gl.deleteFramebuffer(framebuffer);
      gl.deleteRenderbuffer(colour);
      gl.deleteRenderbuffer(depth);
    },
  };
}
