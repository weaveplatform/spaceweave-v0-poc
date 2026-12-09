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
  // A room of each floor finish and a zone, so the ground has every kind of
  // floor: mixed, tiled with its grid, and tinted with a dashed outline.
  rooms: [
    { id: 'office', name: 'Office', zone: 'work', floor: 'wood', polygon: [[0, 0], [6, 0], [6, 8], [0, 8]] },
    { id: 'hall', name: 'Hall', zone: 'service', floor: 'tile', polygon: [[6, 0], [12, 0], [12, 4], [6, 4]] },
    { id: 'commons', name: 'Commons', kind: 'zone', zone: 'social', floor: 'wood', polygon: [[6, 4], [12, 4], [12, 8], [6, 8]] },
  ],
  floorPatches: [{ id: 'mat', floor: 'tile', polygon: [[5, 7], [7, 7], [7, 8], [5, 8]] }],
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
// with a delay, and furniture with its item's id and key.
const delayed = (blocks, delay) => blocks.map((block) => ({ ...block, c: centroid(block.poly), delay }));
// One item's blocks as the scene tags them, so a test can build the same item
// again at another place.
export const itemBlocks = (item) => delayed(furniturePrisms(item), 0.5)
  .map((block) => ({ ...block, kind: 'furniture', itemId: item.id, itemKey: item.id }));

export function sceneBlocks() {
  const { solids, leaves } = wallPrisms(PLAN.walls, WALL_BUILD_HEIGHT, OPTS);
  return {
    walls: { solids: delayed(solids.concat(balustradePrisms(PLAN.VOIDS, WALL_BUILD_HEIGHT)), 0.1), leaves: delayed(leaves, 0.4) },
    furniture: PLAN.furniture.flatMap(itemBlocks),
  };
}

export const STATE = {
  theta: -45, phi: 35.26, wallHeight: 2.7, cutaway: false, cutawayMode: 'exterior', cutHeight: 0.3,
  activeRoom: null, furniture: true, doors: true, glass: true, build: 1, moving: false,
};

// A whole skin as the scene reads it, in the notation the stand-in parser
// below takes. No two materials share a colour, so a test can tell from a
// colour which material was looked up.
export const PALETTE = {
  shadeMin: 0.1, shadeMax: 0.65, hatch: false, shape: { corner: 0, facets: 1 },
  wall: '#e9edf0', wallCap: '#2e3338', glass: '#8fc6e8', door: '#b98a5e',
  wood: '#c99b6d', metal: '#8a949e', fabric: '#3d6f8f', fabricB: '#b5564e',
  cabinet: '#d8dde2', counter: '#bfc6cc', steel: '#a9b3bb', appliance: '#f4f6f8',
  board: '#fafbfc', ceramic: '#ffffff', pot: '#7a5a45', plant: '#3f8f5a', plantLight: '#69b381',
  plinth: '#dfe4e8',
  edge: '#1d2329', edgeWidth: 0.6, edgeOpacity: 0.28,
  floorEdge: '#2a3138', tileLine: '#50606e47', accent: '#2f6fde',
  glassOpacity: 0.38, shadowOpacity: 0, zoneTint: 0.65,
  zone: { meet: '#cfe3f1', work: '#e3ecd9', social: '#f6e3c8', service: '#e6e1ee' },
  floor: { wood: '#e8d3b4', tile: '#eef1f3' },
};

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

// Stands in for the page's blend of two colours: straight in red, green and
// blue, written back in the notation parseColour reads.
export function mixColour(a, b, t) {
  const [from, to] = [a, b].map((css) => parseColour(css).rgb());
  const channel = (name) => Math.round(from[name] + (to[name] - from[name]) * t).toString(16).padStart(2, '0');
  return `#${channel('r')}${channel('g')}${channel('b')}`;
}

// A flat block array as the scene's Map from item key to that item's blocks,
// in item order. Blocks without a key are the one entry under undefined.
export function byItem(blocks) {
  const map = new Map();
  for (const block of blocks) {
    if (!map.has(block.itemKey)) map.set(block.itemKey, []);
    map.get(block.itemKey).push(block);
  }
  return map;
}

// One frame as the scene builds it, from blocks that stay the same arrays
// between frames unless a test replaces them. blocks.furnitureByItem is
// given when a test wants an item's blocks to stay the same array.
export function frameOf(blocks, state = STATE, cutWalls = null) {
  const view = makeView({ theta: state.theta, phi: state.phi, cx: PLAN.WIDTH / 2, cy: PLAN.DEPTH / 2 });
  return {
    state, view, sameView: false, palette: {}, walls: blocks.walls, furniture: blocks.furniture,
    furnitureByItem: blocks.furnitureByItem ?? byItem(blocks.furniture), cutWalls, cutHeight: cutSettings(state, false).cutHeight,
  };
}
