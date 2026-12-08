// The layout editor's state: the furniture being edited, what is selected,
// and undo/redo. Pure, so every rule here is tested without a page.
//
// Positions are plan metres. Moves are applied from where the items were
// when the move began plus the pointer's total travel, so snapping never
// accumulates rounding as a drag goes on, and each move is one undo step.

import { furniturePrisms, pointInPolygon, BLOCKY } from '../geometry.js';

// SNAP is the grid a move lands on unless the caller asks for a free move.
export const SNAP = 0.05;

// SLACK matches the plan checks (test/invariants.mjs): a point within this
// of the outline counts as inside, allowing for half an exterior wall. An
// item the editor lets stand is therefore one the save will accept.
const SLACK = 0.15;
const STYLES = [BLOCKY, { corner: 0.06, facets: 1.5 }];

// The types the palette offers, with the sizes a new one starts at. Each
// must be in plan.Types (trace.go) with its required fields given here.
export const PALETTE = [
  { type: 'desk', label: 'Desk', fields: { w: 1.6, d: 0.8, h: 0.75, rot: 0 } },
  { type: 'chair', label: 'Chair', fields: { size: 0.5, facing: 0 } },
  { type: 'table', label: 'Table', fields: { w: 1.6, d: 0.9, h: 0.74, rot: 0 } },
  { type: 'roundTable', label: 'Round table', fields: { r: 0.6, h: 0.74 } },
  { type: 'locker', label: 'Locker', fields: { w: 0.4, d: 0.5, h: 1.8, rot: 0 } },
  { type: 'cabinet', label: 'Cabinet', fields: { w: 0.8, d: 0.45, h: 0.9, rot: 0 } },
  { type: 'storage', label: 'Storage', fields: { w: 1.0, d: 0.45, h: 1.8, rot: 0 } },
  { type: 'sofa', label: 'Sofa', fields: { w: 2.0, facing: 0 } },
  { type: 'plant', label: 'Plant', fields: { r: 0.3 } },
  { type: 'tree', label: 'Tree', fields: { r: 0.6 } },
];

// Which angle field each turnable type takes, as Oriented in plan.Types
// (trace.go): rot turns the footprint, facing turns a seat. Both are
// degrees clockwise on the plan as drawn (y down). A type in neither, such
// as a round table or a plant, looks the same every way round.
export const ORIENTED = {
  desk: 'rot', counter: 'rot', cabinet: 'rot', storage: 'rot', copier: 'rot', board: 'rot', locker: 'rot',
  table: 'rot', block: 'rot', stairs: 'rot',
  chair: 'facing', armchair: 'facing', tub: 'facing', toilet: 'facing', basin: 'facing', sofa: 'facing',
};

const round = (v, step) => Math.round(v / step) * step;
const fix = (v) => Math.round(v * 1e6) / 1e6; // no 1.2000000000000002 in saved plans

// The outline the plan checks use: the plan's, else its rectangle.
export function outlineOf(plan) {
  return plan.OUTLINE ?? [[0, 0], [plan.WIDTH, 0], [plan.WIDTH, plan.DEPTH], [0, plan.DEPTH]];
}

export function itemInside(item, outline) {
  const inside = ([x, y]) => pointInPolygon([x, y], outline)
    || [-1, 0, 1].some((i) => [-1, 0, 1].some((j) => pointInPolygon([x + i * SLACK, y + j * SLACK], outline)));
  try {
    return STYLES.every((style) => furniturePrisms(item, style).every((p) => p.poly.every(inside)));
  } catch {
    return false; // a shape furniturePrisms cannot build cannot be saved either
  }
}

let counter = 0;
// newId names an item the editor adds: e- and something unlikely to have
// been used, so it never collides with a traced f-<n>.
export function newId(now = Date.now(), rand = Math.random) {
  counter = (counter + 1) % 1296;
  return `e-${now.toString(36)}${counter.toString(36).padStart(2, '0')}${Math.floor(rand() * 1296).toString(36).padStart(2, '0')}`;
}

/**
 * @param {object[]} furniture  the plan's items, each with an id
 * @param {[number, number][]} outline  where items must stay
 * @param {{ makeId?: () => string }} [options]
 */
export function createEditModel(furniture, outline, { makeId = () => newId() } = {}) {
  let items = furniture.map((item) => ({ ...item }));
  let selection = new Set();
  const undoStack = [];
  const redoStack = [];
  // Each change gets a new version; undo and redo restore theirs, so
  // undoing back to what was saved leaves the editor clean again.
  let seq = 0;
  let version = 0;
  let savedVersion = 0;
  // Listeners hear which items' shapes changed: a Set of ids, null when
  // only the selection did, or undefined when anything may have (undo).
  const listeners = new Set();

  // One index per version of the list. It is safe to cache by array identity
  // because items is always replaced (commit, undo, redo, a move's steps),
  // never changed in place; a rebuild per id made a lasso quadratic.
  let indexed = null;
  let index = null;
  const byId = () => {
    if (indexed !== items) { index = new Map(items.map((item) => [item.id, item])); indexed = items; }
    return index;
  };
  const emit = (changed) => { for (const fn of listeners) fn(changed); };
  function commit(next, changed) {
    undoStack.push({ items, selection, version });
    redoStack.length = 0;
    items = next;
    version = ++seq;
    emit(changed);
  }
  const keep = (ids) => new Set([...ids].filter((id) => byId().has(id)));

  return {
    get items() { return items; },
    get selection() { return new Set(selection); },
    get dirty() { return version !== savedVersion; },
    get canUndo() { return undoStack.length > 0; },
    get canRedo() { return redoStack.length > 0; },
    onChange(fn) { listeners.add(fn); return () => listeners.delete(fn); },

    // ---- selection
    select(ids, { add = false } = {}) {
      selection = keep(add ? [...selection, ...ids] : ids);
      emit(null);
    },
    toggle(id) {
      const next = new Set(selection);
      if (next.has(id)) next.delete(id); else next.add(id);
      selection = keep(next);
      emit(null);
    },
    selectAll() { selection = new Set(items.map((item) => item.id)); emit(null); },
    clear() { if (selection.size) { selection = new Set(); emit(null); } },

    // ---- moving
    // startMove fixes where ids are now. to(dx, dy) puts them that far from
    // there, snapped unless free, stopping short of the outline: the whole
    // group moves the largest fraction of the step that keeps every item
    // inside. end() makes it one undo step, if it moved anything.
    startMove(ids = selection) {
      const moving = new Set(ids);
      const start = items;
      const origin = new Map(start.filter((item) => moving.has(item.id)).map((item) => [item.id, item]));
      let last = [0, 0];
      const place = ([dx, dy]) => start.map((item) => (origin.has(item.id)
        ? { ...item, x: fix(item.x + dx), y: fix(item.y + dy) } : item));
      const fits = (next) => next.every((item) => !origin.has(item.id) || itemInside(item, outline));
      return {
        to(dx, dy, { free = false } = {}) {
          const snap = (t) => (free ? t : [round(t[0], SNAP), round(t[1], SNAP)]);
          const ok = (t) => fits(place(t));
          // The furthest point from a (which fits) toward b that fits.
          const furthest = (a, b) => {
            if (ok(snap(b))) return snap(b);
            let lo = 0;
            let hi = 1;
            for (let i = 0; i < 14; i++) {
              const mid = (lo + hi) / 2;
              if (ok(snap([a[0] + (b[0] - a[0]) * mid, a[1] + (b[1] - a[1]) * mid]))) lo = mid; else hi = mid;
            }
            const t = snap([a[0] + (b[0] - a[0]) * lo, a[1] + (b[1] - a[1]) * lo]);
            return ok(t) ? t : a;
          };
          const want = snap([dx, dy]);
          let got = furthest(last, want);
          // Blocked on one axis, keep sliding along the other: a desk
          // dragged into a wall runs along it.
          got = furthest(got, [want[0], got[1]]);
          got = furthest(got, [got[0], want[1]]);
          last = got;
          items = place(got);
          emit(new Set(origin.keys()));
          return got;
        },
        end() {
          const moved = last[0] !== 0 || last[1] !== 0;
          items = start;
          if (moved) commit(place(last), new Set(origin.keys()));
          else emit(new Set(origin.keys()));
          return moved;
        },
        cancel() { items = start; emit(new Set(origin.keys())); },
      };
    },
    nudge(dx, dy) {
      if (!selection.size) return false;
      const move = this.startMove();
      move.to(dx, dy, { free: true });
      return move.end();
    },

    // rotate turns ids a quarter turn clockwise for each of quarters (minus
    // for anticlockwise) about their shared centre, on the snap grid: one
    // item turns in place, a cluster of desk and chairs turns as one. It
    // returns false, changing nothing, if any item would leave the floor.
    rotate(ids = selection, quarters = 1) {
      const chosen = new Set([...ids].filter((id) => byId().has(id)));
      const turn = ((quarters % 4) + 4) % 4;
      if (!chosen.size || !turn) return false;
      const picked = items.filter((item) => chosen.has(item.id));
      const cx = round(picked.reduce((sum, item) => sum + item.x, 0) / picked.length, SNAP);
      const cy = round(picked.reduce((sum, item) => sum + item.y, 0) / picked.length, SNAP);
      const next = items.map((item) => {
        if (!chosen.has(item.id)) return item;
        let [dx, dy] = [item.x - cx, item.y - cy];
        for (let i = 0; i < turn; i++) [dx, dy] = [-dy, dx];
        const out = { ...item, x: fix(cx + dx), y: fix(cy + dy) };
        const field = ORIENTED[item.type];
        if (field) out[field] = fix((((item[field] ?? 0) + 90 * turn) % 360 + 360) % 360);
        return out;
      });
      if (!next.every((item) => !chosen.has(item.id) || itemInside(item, outline))) return false;
      commit(next, chosen);
      return true;
    },

    // ---- adding and removing
    // add places a new item of a palette type at (x, y) on the snap grid,
    // and selects it. It returns the id, or null where it would not fit.
    add(type, x, y) {
      const spec = PALETTE.find((p) => p.type === type);
      if (!spec) throw new Error(`no palette type ${type}`);
      const item = { id: makeId(), type, x: fix(round(x, SNAP)), y: fix(round(y, SNAP)), ...spec.fields };
      if (!itemInside(item, outline)) return null;
      commit([...items, item], new Set([item.id]));
      selection = new Set([item.id]);
      emit(null);
      return item.id;
    },
    // duplicate copies ids offset by (dx, dy), selects the copies and
    // returns their ids. A copy that would leave the floor is placed on
    // top of its original instead, ready to be dragged.
    duplicate(ids = selection, [dx, dy] = [0.5, 0.5]) {
      const index = byId();
      const copies = [...ids].filter((id) => index.has(id)).map((id) => {
        const { id: _, ...rest } = index.get(id);
        const moved = { ...rest, id: makeId(), x: fix(rest.x + dx), y: fix(rest.y + dy) };
        return itemInside(moved, outline) ? moved : { ...moved, x: rest.x, y: rest.y };
      });
      if (!copies.length) return [];
      commit([...items, ...copies], new Set(copies.map((c) => c.id)));
      selection = new Set(copies.map((c) => c.id));
      emit(null);
      return copies.map((c) => c.id);
    },
    remove(ids = selection) {
      const gone = new Set(ids);
      if (!items.some((item) => gone.has(item.id))) return false;
      commit(items.filter((item) => !gone.has(item.id)), gone);
      selection = keep([...selection].filter((id) => !gone.has(id)));
      emit(null);
      return true;
    },

    // ---- history
    undo() {
      const prev = undoStack.pop();
      if (!prev) return false;
      redoStack.push({ items, selection, version });
      ({ items, selection, version } = prev);
      emit(undefined);
      return true;
    },
    redo() {
      const next = redoStack.pop();
      if (!next) return false;
      undoStack.push({ items, selection, version });
      ({ items, selection, version } = next);
      emit(undefined);
      return true;
    },

    // ---- saving
    // toFurniture is what a save sends; markSaved says it was saved, so the
    // editor is clean until the next change (or an undo past the save).
    toFurniture() { return items.map((item) => ({ ...item })); },
    markSaved() { savedVersion = version; emit(null); },
  };
}
