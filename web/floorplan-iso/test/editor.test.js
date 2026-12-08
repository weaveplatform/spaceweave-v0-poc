import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createEditModel, itemInside, newId, ORIENTED, outlineOf, PALETTE, SNAP } from '../js/editor/model.js';
import { createLasso, lassoHits } from '../js/editor/lasso.js';
import { furniturePrisms } from '../js/geometry.js';
import { makeView, PRESETS } from '../js/projection.js';
import { checkPlan } from './invariants.mjs';
import * as office from '../js/plans/roomsketcher-office.js';

// A 10 × 6 m room.
const ROOM = outlineOf({ WIDTH: 10, DEPTH: 6 });
const desk = (id, x, y) => ({ id, type: 'desk', x, y, w: 1.6, d: 0.8, h: 0.75, rot: 0 });
const ids = () => {
  let n = 0;
  return () => `e-${++n}`;
};
const model = (items = [desk('f-1', 2, 2), desk('f-2', 5, 2), desk('f-3', 8, 4)]) => createEditModel(items, ROOM, { makeId: ids() });
const at = (m, id) => m.items.find((item) => item.id === id);

test('the palette offers only types the plan checks know, each complete', () => {
  for (const { type, fields } of PALETTE) {
    const item = { id: 'p', type, x: 5, y: 3, ...fields };
    assert.ok(furniturePrisms(item).length > 0, type);
    assert.ok(itemInside(item, ROOM), `${type} fits the middle of the room`);
  }
  assert.deepEqual(PALETTE.map((p) => p.type).filter((t) => ['locker', 'table', 'tree', 'desk', 'chair'].includes(t)).sort(),
    ['chair', 'desk', 'locker', 'table', 'tree']);
});

test('selection: replace, add, toggle, all and clear, never naming a missing item', () => {
  const m = model();
  m.select(['f-1', 'nope']);
  assert.deepEqual([...m.selection], ['f-1']);
  m.select(['f-2'], { add: true });
  assert.deepEqual([...m.selection].sort(), ['f-1', 'f-2']);
  m.toggle('f-1');
  assert.deepEqual([...m.selection], ['f-2']);
  m.toggle('f-1');
  m.selectAll();
  assert.equal(m.selection.size, 3);
  m.clear();
  assert.equal(m.selection.size, 0);
  assert.equal(m.dirty, false, 'selecting is not an edit');
});

test('a drag snaps from where it began, moves the group together and is one undo step', () => {
  const m = model();
  m.select(['f-1', 'f-2']);
  const move = m.startMove();
  move.to(0.31, 0.12);
  move.to(1.02, 0.49); // the pointer's total travel, not a step
  assert.ok(move.end());
  assert.deepEqual([at(m, 'f-1').x, at(m, 'f-1').y], [3, 2.5]);
  assert.deepEqual([at(m, 'f-2').x, at(m, 'f-2').y], [6, 2.5]);
  assert.deepEqual([at(m, 'f-3').x, at(m, 'f-3').y], [8, 4], 'unselected items stay');
  assert.ok(m.dirty);
  assert.ok(m.undo());
  assert.deepEqual([at(m, 'f-1').x, at(m, 'f-2').x], [2, 5]);
  assert.equal(m.dirty, false, 'undoing every change is clean again');
  assert.ok(m.redo());
  assert.equal(at(m, 'f-1').x, 3);
  assert.equal(m.undo() && m.undo(), false, 'nothing more to undo');
});

test('a free move keeps the exact offset; a move to nowhere is not an edit', () => {
  const m = model();
  m.select(['f-1']);
  let move = m.startMove();
  move.to(0.123, 0, { free: true });
  move.end();
  assert.equal(at(m, 'f-1').x, 2.123);
  move = m.startMove();
  move.to(0.01, 0.02); // snaps to no move
  assert.equal(move.end(), false);
  assert.equal(m.canUndo, true);
  m.undo();
  assert.equal(m.canUndo, false);
  move = m.startMove();
  move.to(1, 1);
  move.cancel();
  assert.equal(at(m, 'f-1').x, 2, 'a cancelled drag leaves things where they were');
});

test('a move stops at the outline, for the group as a whole', () => {
  const m = model();
  m.select(['f-1', 'f-3']);
  const move = m.startMove();
  // f-3 (8, 4) reaches the east wall long before f-1 would.
  const got = move.to(5, 0);
  move.end();
  assert.ok(got[0] > 0 && got[0] < 1.5, `stopped short: ${got}`);
  assert.ok(itemInside(at(m, 'f-3'), ROOM));
  const near = (a, b) => Math.abs(a - b) < 1e-6;
  assert.ok(near(at(m, 'f-1').x - 2, at(m, 'f-3').x - 8), 'the group kept its shape');
  assert.ok(near(Math.round(got[0] / SNAP) * SNAP, got[0]), 'and its snap');
  // Sliding along the wall still works when only one axis is blocked.
  const slide = m.startMove(['f-3']);
  const along = slide.to(3, -1);
  slide.end();
  assert.equal(along[1], -1);
});

test('nudge moves the selection exactly, and nothing without one', () => {
  const m = model();
  assert.equal(m.nudge(0.05, 0), false);
  m.select(['f-2']);
  assert.ok(m.nudge(0.05, -0.5));
  assert.deepEqual([at(m, 'f-2').x, at(m, 'f-2').y], [5.05, 1.5]);
});

test('add places a palette item on the grid, selects it, and refuses the outside', () => {
  const m = model();
  const id = m.add('locker', 4.52, 5.01);
  assert.equal(id, 'e-1');
  assert.deepEqual(at(m, id), { id: 'e-1', type: 'locker', x: 4.5, y: 5, w: 0.4, d: 0.5, h: 1.8, rot: 0 });
  assert.deepEqual([...m.selection], ['e-1']);
  assert.equal(m.add('tree', 40, 3), null);
  assert.equal(m.items.length, 4);
  assert.throws(() => m.add('hovercraft', 1, 1), /no palette type/);
  m.undo();
  assert.equal(m.items.length, 3);
});

test('duplicate copies with new ids beside the originals, or on top where there is no room', () => {
  const m = model();
  m.select(['f-1', 'f-3']);
  const copies = m.duplicate();
  assert.deepEqual(copies, ['e-1', 'e-2']);
  assert.deepEqual([...m.selection], copies);
  assert.deepEqual([at(m, 'e-1').x, at(m, 'e-1').y], [2.5, 2.5]);
  assert.equal(at(m, 'e-1').type, 'desk');
  // f-3 is near the east wall: its copy goes on top of it, not outside.
  m.select(['f-3']);
  const [onTop] = m.duplicate(['f-3'], [3, 0]);
  assert.deepEqual([at(m, onTop).x, at(m, onTop).y], [8, 4]);
  assert.deepEqual(m.duplicate(['nope']), []);
});

test('remove drops items and their selection; the saved layout passes the plan checks', () => {
  const plan = structuredClone(Object.fromEntries(Object.entries(office)));
  plan.furniture = plan.furniture.map((item, i) => ({ ...item, id: `f-${i + 1}` }));
  const m = createEditModel(plan.furniture, outlineOf(plan), { makeId: ids() });
  m.select(['f-1', 'f-2']);
  assert.ok(m.remove());
  assert.equal(m.selection.size, 0);
  assert.equal(m.remove(['f-1']), false, 'already gone');
  m.add('tree', plan.WIDTH / 2, plan.DEPTH / 2);
  m.select(['f-3']);
  m.duplicate();
  m.selectAll();
  const move = m.startMove();
  move.to(0.4, -0.3);
  move.end();
  assert.deepEqual(checkPlan({ ...plan, furniture: m.toFurniture() }), []);
  m.markSaved();
  assert.equal(m.dirty, false);
  m.undo();
  assert.equal(m.dirty, true, 'undoing past the save is a change from what was saved');
});

test('listeners hear which items changed', () => {
  const m = model();
  const heard = [];
  const stop = m.onChange((changed) => heard.push(changed === undefined ? 'all' : changed && [...changed]));
  m.select(['f-1']);
  m.nudge(SNAP, 0);
  m.undo();
  stop();
  m.selectAll();
  assert.deepEqual(heard, [null, ['f-1'], ['f-1'], 'all']);
});

test('new ids are e- prefixed and differ call to call', () => {
  const a = newId(1000, () => 0.5);
  const b = newId(1000, () => 0.5);
  assert.match(a, /^e-[0-9a-z]+$/);
  assert.notEqual(a, b);
});

test('a lasso catches what it looks like it catches, in every view', () => {
  const items = [desk('a', 2, 2), desk('b', 5, 2), desk('c', 8, 4)];
  for (const [name, preset] of Object.entries(PRESETS)) {
    const view = makeView({ ...preset, cx: 5, cy: 3 });
    // A box round a and b on screen.
    const pts = ['a', 'b'].map((id) => items.find((i) => i.id === id)).map((i) => view.project(i.x, i.y, 0));
    const xs = pts.map((p) => p[0]);
    const ys = pts.map((p) => p[1]);
    const [x0, x1, y0, y1] = [Math.min(...xs) - 0.3, Math.max(...xs) + 0.3, Math.min(...ys) - 0.3, Math.max(...ys) + 0.3];
    const lasso = createLasso();
    for (const p of [[x0, y0], [x0 + 0.01, y0], [x1, y0], [x1, y1], [x0, y1]]) lasso.add(p);
    assert.equal(lasso.points.length, 4, 'samples closer than the step are dropped');
    assert.ok(lasso.closed);
    const hits = lassoHits(lasso.points, items, view);
    assert.ok(hits.includes('a') && hits.includes('b'), `${name}: ${hits}`);
  }
  const click = createLasso();
  click.add([0, 0]);
  click.add([0.06, 0]);
  click.add([0.06, 0.06]);
  assert.equal(click.closed, false, 'a wobble is a click');
  assert.deepEqual(lassoHits(click.points.slice(0, 2), items, makeView(PRESETS.plan)), []);
});

test('rotate turns one item in place and a cluster about its centre, a quarter at a time', () => {
  const chair = (id, x, y, facing) => ({ id, type: 'chair', x, y, size: 0.5, facing });
  const m = createEditModel([desk('d', 5, 3), chair('c', 5, 3.7, 270), { id: 'p', type: 'plant', x: 2, y: 2, r: 0.3 }], ROOM, { makeId: ids() });
  // One desk turns where it stands.
  assert.ok(m.rotate(['d']));
  assert.deepEqual([at(m, 'd').x, at(m, 'd').y, at(m, 'd').rot], [5, 3, 90]);
  m.undo();
  // Desk and chair turn together: the chair, south of the desk and facing
  // it (north), ends up west of it, still facing it (east).
  assert.ok(m.rotate(['d', 'c']));
  const [cx, cy] = [at(m, 'c').x, at(m, 'c').y];
  const [dx, dy] = [at(m, 'd').x, at(m, 'd').y];
  assert.ok(Math.abs(cy - dy) < 1e-9 && cx < dx, `chair west of desk: ${cx},${cy} vs ${dx},${dy}`);
  assert.equal(at(m, 'c').facing, 0);
  assert.equal(at(m, 'd').rot, 90);
  // Anticlockwise undoes it; four turns come back round; angles stay in [0, 360).
  assert.ok(m.rotate(['d', 'c'], -1));
  assert.deepEqual([at(m, 'c').x, at(m, 'c').y, at(m, 'c').facing, at(m, 'd').rot], [5, 3.7, 270, 0]);
  assert.ok(m.rotate(['c'], 3));
  assert.equal(at(m, 'c').facing, 180);
  // An unturnable type keeps its fields; zero turns and unknown ids do nothing.
  assert.ok(m.rotate(['p']));
  assert.deepEqual(at(m, 'p'), { id: 'p', type: 'plant', x: 2, y: 2, r: 0.3 });
  assert.equal(m.rotate(['p'], 4), false);
  assert.equal(m.rotate(['nope']), false);
});

test('rotate refuses a turn that would leave the floor', () => {
  // A 3 m bench along the south wall of a 10 × 2 m corridor cannot stand up.
  const corridor = outlineOf({ WIDTH: 10, DEPTH: 2 });
  const bench = { id: 'b', type: 'table', x: 5, y: 1, w: 3, d: 0.6, h: 0.74, rot: 0 };
  const m = createEditModel([bench], corridor);
  assert.equal(m.rotate(['b']), false);
  assert.deepEqual(at(m, 'b'), bench);
  assert.equal(m.canUndo, false);
});

test('every palette type and turnable type agrees with the plan vocabulary', () => {
  for (const [type, field] of Object.entries(ORIENTED)) {
    assert.ok(['rot', 'facing'].includes(field), type);
    const spec = PALETTE.find((p) => p.type === type);
    if (spec) assert.ok(field in spec.fields, `${type} starts with its ${field}`);
  }
});

// Counts the Maps and Sets built while fn runs. They are restored before
// fn's result reaches any assertion, which builds collections of its own.
function constructions(fn) {
  const { Map: RealMap, Set: RealSet } = globalThis;
  let count = 0;
  globalThis.Map = class extends RealMap { constructor(...a) { super(...a); count++; } };
  globalThis.Set = class extends RealSet { constructor(...a) { super(...a); count++; } };
  try { fn(); } finally { globalThis.Map = RealMap; globalThis.Set = RealSet; }
  return count;
}

test('selection and rotation build the same number of indexes for 9 items as for 900', () => {
  const grid = (n) => {
    const side = Math.sqrt(n);
    return Array.from({ length: n }, (_, i) => ({
      id: `p-${i}`, type: 'plant', r: 0.3,
      x: 100 + ((i % side) - (side - 1) / 2) * 2, y: 100 + (Math.floor(i / side) - (side - 1) / 2) * 2,
    }));
  };
  const outline = outlineOf({ WIDTH: 200, DEPTH: 200 });
  const counts = (n) => {
    const items = grid(n);
    const all = items.map((item) => item.id);
    const fresh = () => createEditModel(items, outline, { makeId: ids() });
    const out = {};
    let m = fresh();
    out.select = constructions(() => m.select(all));
    out.toggle = constructions(() => m.toggle(all[0]));
    m = fresh();
    let turned;
    out.rotate = constructions(() => { turned = m.rotate(all); });
    assert.ok(turned, 'the rotation was applied');
    m = fresh();
    out.remove = constructions(() => m.remove(all));
    return out;
  };
  const small = counts(9);
  const large = counts(900);
  assert.deepEqual(large, small);
});
