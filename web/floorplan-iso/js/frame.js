// What every renderer needs to turn the page's state into one frame: the
// drawing scale and the rules for which blocks are drawn and how tall. No DOM
// and no d3, so a renderer and its Node tests share one copy of each rule.

export const PX_PER_M = 40;
export const PLINTH = 0.22;

// Only big surfaces get pencil hatching: hatching every chair face doubles the
// path count for detail too small to read.
export const HATCHED = new Set(['wall', 'cabinet', 'counter', 'appliance', 'door', 'plinth']);

// What makes a selected item's colour from its own: red, green and blue
// times the brightness, then the saturation matrix, each step clamped. Both
// renderers read the two numbers from here, so a selected item is one colour
// whichever draws it.
export const SELECTED_BRIGHTNESS = 1.15;
export const SELECTED_SATURATION = 1.2;

// How far a block has risen at this point of the build. The cubic is written
// out in d3.easeCubicOut's own order of operations, so the result matches it
// to the bit and a picture drawn through here is the one d3 drew.
export function growth(build, delay) {
  const t = Math.max(0, Math.min(1, (build - delay) / 0.22));
  const u = t - 1;
  return u * u * u + 1;
}

// cutSettings is the height cut walls are lowered to and which walls the
// cutaway picks: those of the active room, those facing the viewer, or none
// (mode null). Room mode without an active room cuts nothing rather than
// falling back to the exterior.
export function cutSettings(state, hasActiveRoom) {
  const cutHeight = Math.max(0, Math.min(state.wallHeight, state.cutHeight ?? 0.3));
  let mode = null;
  if (state.cutaway && cutHeight < state.wallHeight) {
    mode = state.cutawayMode ?? (hasActiveRoom ? 'room' : 'exterior');
    if (mode === 'room' ? !hasActiveRoom : mode !== 'exterior') mode = null;
  }
  return { cutHeight, mode };
}

// blockSpan is the height range a block is drawn at, or null when it is not
// drawn: a cut wall whose base is at or above the cut, or a block the build
// has not reached. 0.002 hides a block until it is tall enough to see.
export function blockSpan(z0, z1, { cut, cutHeight, growth: g }) {
  if (cut) {
    z1 = Math.min(z1, cutHeight);
    if (z0 >= z1) return null;
  }
  if (g < 0.002) return null;
  return [z0 * g, z1 * g];
}
