// A floor the size at which the renderer was seen to lag: about 1,400 walls and
// 800 furniture items. It is generated here, rather than traced, so that a
// floor of that size can be committed without committing anyone's drawing.
// Every performance measurement is taken on it, so its content is pinned by
// test/large-floor.test.js: a change to what this file builds changes the
// digest there and makes earlier measurements incomparable.
//
// Nothing here may depend on the machine or the moment (no randomness, no
// clock): variety comes from arithmetic on loop indices, and every number is
// rounded to a millimetre on the way out so the output is identical across
// platforms.

import {
  THICKNESS as KIT_THICKNESS, door, doubleDoor, win, opening, column, rect, desk, chair, plant,
  roundTable, sofa, box, E, S, W, N,
} from './kit.js';

const FLOOR_WIDTH = 100;
const FLOOR_DEPTH = 60;
const PX_PER_METRE = 40;

// The four facade bands of private rooms. `along` is the run of the facade the
// rooms share, `depth` how far they reach into the floor. `at` maps a point
// given as (distance along the facade, distance in from it) to plan
// coordinates, so one description of a room serves all four sides. `inward` is
// the bearing from the facade into the floor and `outward` the compass side a
// door leaf opens to: into the room, clear of the circulation outside it.
const BANDS = [
  { key: 'n', name: 'North', from: 0, to: FLOOR_WIDTH, count: 16, depth: 6, at: (u, v) => [u, v], inward: S, outward: 'N', turn: 0 },
  { key: 's', name: 'South', from: 0, to: FLOOR_WIDTH, count: 16, depth: 6, at: (u, v) => [u, FLOOR_DEPTH - v], inward: N, outward: 'S', turn: 0 },
  { key: 'w', name: 'West', from: 6, to: 54, count: 8, depth: 5, at: (u, v) => [v, u], inward: E, outward: 'W', turn: 90 },
  { key: 'e', name: 'East', from: 6, to: 54, count: 8, depth: 5, at: (u, v) => [FLOOR_WIDTH - v, u], inward: W, outward: 'E', turn: 90 },
];

// The service core in the middle of the floor: two rows of six tiled rooms.
const CORE = { x0: 38, x1: 62, y0: 22, y1: 38, columns: 6 };
const CORE_NAMES = [
  'Lift lobby', 'Stair A', 'Washroom A', 'Washroom B', 'Stair B', 'Riser',
  'Print room', 'Store A', 'Kitchen', 'Plant room', 'Store B', 'Cleaner',
];

// Structure: columns every other window bay across, and midway between the
// desk rows down, so a column never lands in a desk.
const COLUMN_PITCH_X = 6.25;
const COLUMN_ROWS = [14, 22, 30, 38, 46];
const BENCH_ROWS = [10, 18, 26, 34, 42, 50];
// A bench is four desks long on each side of its spine; three benches fill a
// row of one open-plan field, with a 2.4 m cross aisle between them.
const DESK_PITCH = 1.6;
const BENCH_STARTS = [9.5, 18.3, 27.1];
const SCREEN = 0.05;

const pad = (n, width = 2) => String(n).padStart(width, '0');

// Rounds every number in the plan to a millimetre. Done once on the finished
// plan rather than at each call site, so a coordinate added later cannot be
// forgotten and carry platform-dependent digits into the digest.
function millimetres(value) {
  if (typeof value === 'number') return +value.toFixed(3);
  if (Array.isArray(value)) return value.map(millimetres);
  if (value && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([key, v]) => [key, millimetres(v)]));
  }
  return value;
}

export function buildLargeFloor() {
  const walls = [];
  const rooms = [];
  const furniture = [];
  const wall = (id, kind, from, to, openings = [], extra = {}) => walls.push({ id, kind, from, to, openings, ...extra });
  const space = (id, name, zone, floor, polygon, extra = {}) => rooms.push({ id, name, zone, floor, polygon, ...extra });

  facade(wall);
  for (const band of BANDS) privateRooms(band, wall, space, furniture);
  core(wall, space, furniture);
  columns(walls);
  openPlan(wall, space, furniture);
  commons(wall, space, furniture);

  return millimetres({
    SOURCE: {
      title: 'Large floor',
      credit: 'Generated in code',
      // The page shows this as the plan's source link, and the generator is
      // the only source there is.
      url: 'js/plans/large-floor.js',
      pxPerMetre: PX_PER_METRE,
      originPx: [0, 0],
      sizePx: [Math.round(FLOOR_WIDTH * PX_PER_METRE), Math.round(FLOOR_DEPTH * PX_PER_METRE)],
    },
    WIDTH: FLOOR_WIDTH,
    DEPTH: FLOOR_DEPTH,
    ENTRANCE: [FLOOR_WIDTH / 2, 20],
    THICKNESS: { ...KIT_THICKNESS },
    walls,
    rooms,
    floorPatches: [],
    furniture,
  });
}

// Exterior walls in window bays: 32 across and 20 down, one window each.
function facade(wall) {
  const sides = [
    { key: 'n', bays: 32, length: FLOOR_WIDTH, at: (u) => [u, 0] },
    { key: 's', bays: 32, length: FLOOR_WIDTH, at: (u) => [u, FLOOR_DEPTH] },
    { key: 'w', bays: 20, length: FLOOR_DEPTH, at: (u) => [0, u] },
    { key: 'e', bays: 20, length: FLOOR_DEPTH, at: (u) => [FLOOR_WIDTH, u] },
  ];
  for (const side of sides) {
    const bay = side.length / side.bays;
    for (let i = 0; i < side.bays; i++) {
      const u0 = i * bay;
      const u1 = u0 + bay;
      wall(`x-${side.key}-${pad(i + 1)}`, 'exterior', side.at(u0), side.at(u1), [win(u0 + 0.7, u1 - 0.7)]);
    }
  }
}

// One band of offices and meeting rooms along a facade. Each room has a front
// of five modules, one of which holds the door, and the other four are built
// from half-module panels, as a partition system is: that is where much of the
// floor's wall count comes from.
function privateRooms(band, wall, space, furniture) {
  const length = (band.to - band.from) / band.count;
  const module = length / 5;
  const middle = (band.from + band.to) / 2;
  const corners = (u0, v0, u1, v1) => {
    const [ax, ay] = band.at(u0, v0);
    const [bx, by] = band.at(u1, v1);
    return [Math.min(ax, bx), Math.min(ay, by), Math.max(ax, bx), Math.max(ay, by)];
  };
  let offices = 0;
  let meetings = 0;
  let projects = 0;

  for (let i = 0; i < band.count; i++) {
    const u0 = band.from + i * length;
    const u1 = u0 + length;
    const uc = (u0 + u1) / 2;
    const id = `${band.key}-${pad(i + 1)}`;
    const meeting = i % 4 === 1;
    const glazed = i % 3 !== 0;
    const kind = glazed ? 'glass' : 'interior';

    // The door sits at the end nearer the middle of the band: at a corner of
    // the floor the other end of the front is closed off by the next band.
    const doorModule = uc < middle ? 4 : 0;
    const d0 = u0 + doorModule * module;
    wall(`f-${id}-door`, kind, band.at(d0, band.depth), band.at(d0 + module, band.depth),
      [door(d0 + (module - 0.9) / 2, d0 + (module + 0.9) / 2, band.outward)]);
    for (let m = 0; m < 5; m++) {
      if (m === doorModule) continue;
      for (let p = 0; p < 2; p++) {
        const a = u0 + (m + p / 2) * module;
        wall(`f-${id}-${m}${p}`, kind, band.at(a, band.depth), band.at(a + module / 2, band.depth));
      }
    }
    if (i < band.count - 1) wall(`p-${id}`, 'interior', band.at(u1, 0), band.at(u1, band.depth));

    const polygon = rect(...corners(u0, 0, u1, band.depth));
    if (meeting) {
      meetings++;
      space(`m-${id}`, `${band.name} meeting room ${meetings}`, 'meet', 'wood', polygon);
      const vc = band.depth / 2;
      const [tx, ty] = band.at(uc, vc);
      furniture.push(roundTable(tx, ty, 0.9));
      for (const [du, dv] of [[-1.3, 0], [1.3, 0], [0, -1.3], [0, 1.3]]) {
        // Each seat faces the table, whichever way the band has turned it.
        const [x, y] = band.at(uc + du, vc + dv);
        const facing = Math.abs(x - tx) > Math.abs(y - ty) ? (x < tx ? E : W) : (y < ty ? S : N);
        furniture.push(chair(x, y, facing));
      }
    } else if (i % 4 === 3) {
      projects++;
      space(`j-${id}`, `${band.name} project room ${projects}`, 'work', 'carpet', polygon);
      furniture.push(sofa(...band.at(uc, 1.6), 2, band.inward));
      const c0 = doorModule === 0 ? u1 - 0.7 : u0 + 0.2;
      furniture.push(box('cabinet', ...corners(c0, 1, c0 + 0.5, 2.8), 1.1));
    } else {
      offices++;
      space(`o-${id}`, `${band.name} office ${offices}`, 'work', 'carpet', polygon);
      // The occupant sits with the window behind and the door in view.
      furniture.push(desk(...band.at(uc, 2.2), 1.6, 0.8, band.turn));
      furniture.push(chair(...band.at(uc, 1.45), band.inward));
      // The cabinet stands against the partition away from the door, clear of
      // the leaf's swing.
      const c0 = doorModule === 0 ? u1 - 0.7 : u0 + 0.2;
      furniture.push(box('cabinet', ...corners(c0, 1, c0 + 0.5, 2.8), 1.1));
    }
  }
}

function core(wall, space, furniture) {
  const width = (CORE.x1 - CORE.x0) / CORE.columns;
  const yMid = (CORE.y0 + CORE.y1) / 2;
  for (let k = 0; k <= CORE.columns; k++) {
    const x = CORE.x0 + k * width;
    wall(`c-v-${k}-n`, 'interior', [x, CORE.y0], [x, yMid]);
    wall(`c-v-${k}-s`, 'interior', [x, yMid], [x, CORE.y1]);
  }
  for (let k = 0; k < CORE.columns; k++) {
    const x0 = CORE.x0 + k * width;
    const x1 = x0 + width;
    const xc = (x0 + x1) / 2;
    // Lobbies and stairs take a double door; the leaves open into the room so
    // they do not stand in the circulation round the core.
    const leaf = (swing) => (k % 3 === 1 ? doubleDoor(xc - 0.8, xc + 0.8, swing) : door(xc - 0.45, xc + 0.45, swing));
    wall(`c-n-${k}`, 'interior', [x0, CORE.y0], [x1, CORE.y0], [leaf('S')]);
    wall(`c-m-${k}`, 'interior', [x0, yMid], [x1, yMid]);
    wall(`c-s-${k}`, 'interior', [x0, CORE.y1], [x1, CORE.y1], [leaf('N')]);
    // Tiled throughout: the tile grid is one of the costs the floor is here
    // to measure.
    space(`c-${pad(k + 1)}`, CORE_NAMES[k], 'service', 'tile', rect(x0, CORE.y0, x1, yMid));
    space(`c-${pad(k + 7)}`, CORE_NAMES[k + 6], 'service', 'tile', rect(x0, yMid, x1, CORE.y1));
  }
  // Fittings against the spine wall of the print room, the stores and the kitchen.
  furniture.push(box('copier', CORE.x0 + 0.4, yMid + 0.2, CORE.x0 + 1.4, yMid + 0.9, 1.1));
  furniture.push(box('storage', CORE.x0 + 4.3, yMid + 0.2, CORE.x0 + 7.7, yMid + 0.8, 1.8));
  furniture.push(box('counter', CORE.x0 + 8.3, yMid + 0.2, CORE.x0 + 11.7, yMid + 0.85, 0.9));
  furniture.push(box('storage', CORE.x0 + 16.3, yMid + 0.2, CORE.x0 + 19.7, yMid + 0.8, 1.8));
}

function columns(walls) {
  for (const y of COLUMN_ROWS) {
    for (let k = 1; k * COLUMN_PITCH_X < FLOOR_WIDTH; k++) {
      const x = k * COLUMN_PITCH_X;
      // The core's own walls carry the floor above it.
      if (x >= CORE.x0 && x <= CORE.x1 && y >= CORE.y0 && y <= CORE.y1) continue;
      walls.push(column(`col-${pad(k)}-${y}`, x, y));
    }
  }
}

// The two open-plan fields either side of the core: rows of benches, each a
// spine of screens with desks on both sides and a divider between neighbours.
function openPlan(wall, space, furniture) {
  let seat = 0;
  let named = 0;
  const fields = [
    { key: 'w', name: 'West', x: (u) => u, x0: 5, x1: CORE.x0 },
    { key: 'e', name: 'East', x: (u) => FLOOR_WIDTH - u, x0: CORE.x1, x1: FLOOR_WIDTH - 5 },
  ];
  for (const field of fields) {
    // Six neighbourhoods a field, so the zones tile it without overlapping.
    const xMid = (field.x0 + field.x1) / 2;
    [[6, 22], [22, 38], [38, 54]].forEach(([y0, y1], row) => {
      space(`z-${field.key}-${row * 2 + 1}`, `${field.name} neighbourhood ${row * 2 + 1}`, 'work', 'carpet', rect(field.x0, y0, xMid, y1), { kind: 'zone' });
      space(`z-${field.key}-${row * 2 + 2}`, `${field.name} neighbourhood ${row * 2 + 2}`, 'work', 'carpet', rect(xMid, y0, field.x1, y1), { kind: 'zone' });
    });

    BENCH_ROWS.forEach((y, r) => {
      BENCH_STARTS.forEach((start, b) => {
        const id = `s-${field.key}-${r}${b}`;
        // u runs along the bench from its start; the east field mirrors the west.
        const at = (u) => field.x(start + u);
        for (let k = 0; k < 8; k++) {
          wall(`${id}-spine-${k}`, 'interior', [at(k * 0.8), y], [at((k + 1) * 0.8), y], [], { thickness: SCREEN });
        }
        for (let k = 0; k <= 4; k++) {
          wall(`${id}-n-${k}`, 'interior', [at(k * DESK_PITCH), y - 0.8], [at(k * DESK_PITCH), y], [], { thickness: SCREEN });
          wall(`${id}-s-${k}`, 'interior', [at(k * DESK_PITCH), y], [at(k * DESK_PITCH), y + 0.8], [], { thickness: SCREEN });
        }
        for (let k = 0; k < 4; k++) {
          const x = at((k + 0.5) * DESK_PITCH);
          for (const [side, facing] of [[-1, S], [1, N]]) {
            seat++;
            furniture.push(desk(x, y + side * 0.42, 1.5, 0.74));
            // About half the seats are assigned, in a pattern that mixes
            // named and free seats along every bench.
            const assigned = (seat + r + b) % 2 === 0;
            if (assigned) named++;
            furniture.push(chair(x, y + side * 1.2, facing, assigned ? `Seat ${pad(named, 3)}` : undefined));
          }
        }
      });
    });

    // Storage runs on the column lines, between the columns.
    COLUMN_ROWS.forEach((y, r) => {
      for (let bay = 1; bay <= 4; bay++) {
        if ((r + bay) % 2) continue;
        const a = field.x(bay * COLUMN_PITCH_X + 1);
        const b = field.x(bay * COLUMN_PITCH_X + 5.25);
        furniture.push(box('storage', Math.min(a, b), y - 0.25, Math.max(a, b), y + 0.25, 1.1));
      }
    });
  }
}

// The shared areas north and south of the core: two back-to-back rows of
// focus booths and a lounge between them and the core.
function commons(wall, space, furniture) {
  const sides = [
    { key: 'n', name: 'North', y: (v) => v, toCore: S },
    { key: 's', name: 'South', y: (v) => FLOOR_DEPTH - v, toCore: N },
  ];
  const BOOTHS = 12;
  const BOOTH = 1.5;
  const x0 = (FLOOR_WIDTH - BOOTHS * BOOTH) / 2;
  for (const side of sides) {
    const ys = [side.y(6), side.y(22)].sort((a, b) => a - b);
    space(`z-${side.key}-commons`, `${side.name} commons`, 'social', 'wood', rect(CORE.x0, ys[0], CORE.x1, ys[1]), { kind: 'zone' });

    // v is the distance in from the facade; the booths back onto v = 11.
    for (let k = 0; k <= BOOTHS; k++) {
      wall(`b-${side.key}-side-${pad(k)}`, 'interior', [x0 + k * BOOTH, side.y(9.5)], [x0 + k * BOOTH, side.y(12.5)]);
    }
    for (let k = 0; k < BOOTHS; k++) {
      const a = x0 + k * BOOTH;
      const xc = a + BOOTH / 2;
      wall(`b-${side.key}-back-${pad(k)}`, 'interior', [a, side.y(11)], [a + BOOTH, side.y(11)]);
      // An open mouth, not a door: a booth this small has no room for a leaf.
      wall(`b-${side.key}-out-${pad(k)}`, 'glass', [a, side.y(9.5)], [a + BOOTH, side.y(9.5)], [opening(xc - 0.4, xc + 0.4)]);
      wall(`b-${side.key}-in-${pad(k)}`, 'glass', [a, side.y(12.5)], [a + BOOTH, side.y(12.5)], [opening(xc - 0.4, xc + 0.4)]);
      // A shelf to stand at, against the back wall, in alternate rows.
      const [v0, v1] = k % 2 === 0 ? [10.55, 10.9] : [11.1, 11.45];
      const ys = [side.y(v0), side.y(v1)].sort((p, q) => p - q);
      furniture.push(box('counter', a + 0.2, ys[0], a + BOOTH - 0.2, ys[1], 1.05));
    }

    for (const x of [45, 55]) {
      furniture.push(roundTable(x, side.y(18), 0.6, 0.45));
      furniture.push(sofa(x, side.y(16.6), 2, side.toCore));
    }
    furniture.push(plant(40, side.y(18), 0.4));
    furniture.push(plant(60, side.y(18), 0.4));
  }
}

export const { SOURCE, WIDTH, DEPTH, ENTRANCE, THICKNESS, walls, rooms, floorPatches, furniture } = buildLargeFloor();
