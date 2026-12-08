// A small floor for the WebGL tests: every kind of wall block (a run, a door
// and a double door with their headers and leaves, a window's sill, pane and
// header), a void with its balustrades, and furniture with ids. It is written
// here, not loaded, so the tests need nothing but the modules they prove.

import { balustradePrisms, centroid, furniturePrisms, wallPrisms } from '../js/geometry.js';
import { cutSettings } from '../js/frame.js';
import { makeView } from '../js/projection.js';
import { WALL_BUILD_HEIGHT } from '../js/gl/span.js';

export const PLAN = {
  WIDTH: 12,
  DEPTH: 8,
  THICKNESS: { exterior: 0.3, interior: 0.12, glass: 0.06 },
  ENTRANCE: [6, 8],
  VOIDS: [[[8, 5], [10, 5], [10, 7], [8, 7]]],
  walls: [
    { id: 'north', kind: 'exterior', from: [0, 0], to: [12, 0], openings: [{ a: 2, b: 4, kind: 'window', sill: 0.9, head: 2.1 }] },
    { id: 'east', kind: 'exterior', from: [12, 0], to: [12, 8] },
    { id: 'south', kind: 'exterior', from: [12, 8], to: [0, 8], openings: [{ a: 5, b: 7, kind: 'double-door', swing: 'N' }] },
    { id: 'west', kind: 'exterior', from: [0, 8], to: [0, 0] },
    { id: 'mid', kind: 'interior', from: [6, 0], to: [6, 4], openings: [{ a: 1, b: 2, kind: 'door', swing: 'E', hinge: 'a' }] },
    { id: 'screen', kind: 'glass', from: [6, 4], to: [9, 4] },
  ],
  rooms: [
    { id: 'office', name: 'Office', polygon: [[0, 0], [6, 0], [6, 8], [0, 8]] },
    { id: 'hall', name: 'Hall', polygon: [[6, 0], [12, 0], [12, 8], [6, 8]] },
  ],
  furniture: [
    { id: 'f-1', type: 'desk', x: 2, y: 2, w: 1.6, d: 0.8 },
    { id: 'f-2', type: 'desk', x: 2, y: 5, w: 1.6, d: 0.8, rot: 90 },
    { id: 'f-3', type: 'block', x: 9, y: 2, w: 1, d: 1, h: 1.2, mat: 'cabinet' },
  ],
};

export const OPTS = { thickness: PLAN.THICKNESS, width: PLAN.WIDTH, depth: PLAN.DEPTH };

// The blocks at wall height H, as the two builders give them.
export function wallBlocks(H) {
  const { solids, leaves } = wallPrisms(PLAN.walls, H, OPTS);
  return [...solids, ...balustradePrisms(PLAN.VOIDS, H), ...leaves];
}

// The blocks a scene hands a renderer that asks for walls built once: tagged
// with a delay, and furniture with its item's id.
const delayed = (blocks, delay) => blocks.map((block) => ({ ...block, c: centroid(block.poly), delay }));
export function sceneBlocks() {
  const { solids, leaves } = wallPrisms(PLAN.walls, WALL_BUILD_HEIGHT, OPTS);
  return {
    walls: { solids: delayed(solids.concat(balustradePrisms(PLAN.VOIDS, WALL_BUILD_HEIGHT)), 0.1), leaves: delayed(leaves, 0.4) },
    furniture: PLAN.furniture.flatMap((item) => delayed(furniturePrisms(item), 0.5)
      .map((block) => ({ ...block, kind: 'furniture', itemId: item.id }))),
  };
}

export const STATE = {
  theta: -45, phi: 35.26, wallHeight: 2.7, cutaway: false, cutawayMode: 'exterior', cutHeight: 0.3,
  activeRoom: null, furniture: true, doors: true, glass: true, build: 1, moving: false,
};

// The part of a skin the renderer reads, with the default skin's outline.
export const PALETTE = { edge: '#1d2329', edgeWidth: 0.6, edgeOpacity: 0.28 };

// Stands in for the page's colour parser, which Node does not have: reads
// #rrggbb and #rrggbbaa and answers as that parser does, with an object
// whose rgb() has channels 0..255 and an opacity 0..1, or null.
export function parseColour(css) {
  const hex = /^#([0-9a-f]{6})([0-9a-f]{2})?$/i.exec(css);
  if (!hex) return null;
  const channel = (i) => parseInt(hex[1].slice(i, i + 2), 16);
  const colour = { r: channel(0), g: channel(2), b: channel(4), opacity: hex[2] ? parseInt(hex[2], 16) / 255 : 1 };
  return { rgb: () => colour };
}

// One frame as the scene builds it, from blocks that stay the same arrays
// between frames unless a test replaces them.
export function frameOf(blocks, state = STATE, cutWalls = null) {
  const view = makeView({ theta: state.theta, phi: state.phi, cx: PLAN.WIDTH / 2, cy: PLAN.DEPTH / 2 });
  return {
    state, view, sameView: false, palette: {}, walls: blocks.walls, furniture: blocks.furniture,
    cutWalls, cutHeight: cutSettings(state, false).cutHeight,
  };
}
