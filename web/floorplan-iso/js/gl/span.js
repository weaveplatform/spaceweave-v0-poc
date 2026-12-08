// The height range the vertex shader gives a block, written in JavaScript so
// Node tests can hold the shader to it. SPAN_GLSL in shaders.js is the same
// arithmetic; a change to one is a change to both.

import { growth } from '../frame.js';

// Wall blocks are built once, this tall, and capped in the shader, so wall
// height is a number sent each frame and never a rebuild. It only has to
// exceed every real wall: each block that exists at some wall height exists
// at this one.
export const WALL_BUILD_HEIGHT = 1000;

// shaderSpan is [z0, z1] as drawn, or null when the block is not drawn.
// Capping both ends is what makes one build serve every wall height: a
// header that starts above the wall collapses to nothing, and a pane or a
// sill stops at the wall's top. A door leaf stops a little short of it so it
// does not stand taller than the walls round it. Furniture has no cap.
export function shaderSpan(block, { wallHeight, cut, cutHeight, build }) {
  let cap = Infinity;
  if (block.kind === 'wall') cap = wallHeight;
  else if (block.kind === 'door') cap = 0.96 * wallHeight;
  const z0 = Math.min(block.z0, cap);
  let z1 = Math.min(block.z1, cap);
  if (cut) z1 = Math.min(z1, cutHeight);
  const g = growth(build, block.delay);
  // 0.002 is blockSpan's threshold in frame.js: a block is hidden until it
  // is tall enough to see.
  if (z1 <= z0 || g < 0.002) return null;
  return [z0 * g, z1 * g];
}
