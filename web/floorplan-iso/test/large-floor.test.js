// The large floor is the fixture every rendering measurement is taken on, so
// these tests hold it to the size the lag was seen at and to one exact build.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { buildLargeFloor } from '../js/plans/large-floor.js';
import { PLANS } from '../js/plans/index.js';
import { furniturePrisms, polygonArea, projectPrism, wallPrisms, withItemIds } from '../js/geometry.js';
import { makeView, PRESETS } from '../js/projection.js';

// The height the page opens at (state.wallHeight in js/main.js). Block and
// face counts depend on it: a window's head and a door's head are above it.
const OPENING_WALL_HEIGHT = 1.5;

// The recorded baseline of the interaction trial is only comparable while this
// digest holds. A change to it means the floor being measured has changed, so
// the baseline must be recorded again.
const DIGEST = '5db70b30dff0791f81e4cd71d47395d434fa25fc1f2c37b45ecc8c126ad3c6e8';

const between = (value, lo, hi, what) => assert.ok(value >= lo && value <= hi, `${what}: ${value} is outside ${lo}–${hi}`);
const atLeast = (value, min, what) => assert.ok(value >= min, `${what}: ${value} is under ${min}`);

test('the large floor is the size the lag was measured at', () => {
  const { WIDTH, DEPTH, THICKNESS, walls, rooms, furniture } = buildLargeFloor();
  const { solids, leaves } = wallPrisms(walls, OPENING_WALL_HEIGHT, { thickness: THICKNESS, width: WIDTH, depth: DEPTH });
  const blocks = [...solids, ...leaves, ...furniture.flatMap((item) => furniturePrisms(item))];
  const view = makeView({ ...PRESETS.iso, cx: WIDTH / 2, cy: DEPTH / 2 });
  const faces = blocks.reduce((sum, block) => sum + projectPrism(block, view).faces.length, 0);

  // Blocks and faces are the measured 3,873 and 12,103, 10% either way: they
  // are what the renderer's cost follows.
  between(walls.length, 1350, 1450, 'walls');
  between(furniture.length, 780, 820, 'furniture items');
  between(rooms.length, 70, 90, 'spaces');
  between(blocks.length, 3486, 4260, 'blocks');
  between(faces, 10893, 13313, 'faces');

  const ofType = (type) => furniture.filter((item) => item.type === type);
  const openings = walls.flatMap((wall) => wall.openings ?? []);
  const tiled = rooms.filter((room) => room.floor === 'tile');
  atLeast(ofType('desk').length, 300, 'desks');
  atLeast(ofType('chair').length, 300, 'chairs');
  atLeast(new Set(furniture.map((item) => item.type)).size, 6, 'furniture types');
  atLeast(ofType('chair').filter((item) => item.label).length, 100, 'labelled chairs');
  atLeast(walls.filter((wall) => wall.kind === 'glass').length, 20, 'glass walls');
  atLeast(openings.filter((o) => o.kind === 'window').length, 60, 'windows');
  atLeast(openings.filter((o) => o.kind === 'door' || o.kind === 'double-door').length, 40, 'doors');
  atLeast(rooms.filter((room) => room.kind === 'zone').length, 5, 'zones');
  atLeast(tiled.length, 4, 'tiled rooms');
  atLeast(tiled.reduce((sum, room) => sum + polygonArea(room.polygon), 0), 300, 'tiled area in m²');
});

test('the large floor is generated the same way every time', () => {
  const first = JSON.stringify(buildLargeFloor());
  assert.equal(JSON.stringify(buildLargeFloor()), first);
  assert.equal(createHash('sha256').update(first).digest('hex'), DIGEST);
});

test('the large floor is listed with the examples', async () => {
  const entries = PLANS.filter((plan) => plan.id === 'large-floor');
  assert.equal(entries.length, 1);
  const [entry] = entries;
  assert.equal(typeof entry.method, 'string');
  assert.notEqual(entry.method, '');
  const ids = withItemIds(await entry.load()).furniture.map((item) => item.id);
  assert.ok(ids.every((id) => typeof id === 'string' && id !== ''));
  assert.equal(new Set(ids).size, ids.length);
});
