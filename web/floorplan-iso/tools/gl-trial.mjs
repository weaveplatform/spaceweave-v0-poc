#!/usr/bin/env node
// Checks, in a real Chrome, what only a graphics card can show of the WebGL
// renderer: that the canvas is the stage's size, that the picture answers to
// the page's state, that it survives a lost context, that the outlines keep
// their width and show over their own faces, that every skin's colours reach
// the pixels, that glazing is drawn and can be switched off, that the SVG
// holds the overlay and nothing of the floor, that the overlay lies where
// the canvas puts the floor, that selections and highlights reach the
// pixels, that a pick finds what the SVG renderer's hit test finds, that
// the pointer and the keyboard select as they do there, that moving an
// item uploads that item's bytes and nothing else, that a skin's
// whole-picture effect is on the canvas at rest and off while the picture
// moves, that the hatching falls on side faces of the hatched skin alone,
// that hovering over a filtered canvas drops no frame, and that a browser
// without WebGL2, or one whose WebGL2 fails once the page has started, is
// shown the floor by the SVG renderer with nothing left over. Which calls a
// change costs is proven without a browser, in
// test/gl-renderer.test.js; frame rates are the interaction trial's job.
//
// --screenshots <dir> runs no check. It saves a picture of the large floor
// in every skin from each renderer, as the page shows it once loaded and at
// rest, for a person to compare; the pictures are not for committing.
//
// Attach to an isolated Chrome debugging port; open and close only our own tab.
// The output holds check names, booleans and counts of pixels, never
// coordinates.
import { mkdir, writeFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { PRESETS } from '../js/projection.js';
import { SETTLE_MS } from '../js/render.js';
import { connect } from './browser.mjs';

const USAGE = 'usage: gl-trial.mjs <site-url> <output.json> [--screenshots <dir>]';
// A built-in plan, so the static site is enough: no product API is needed.
const PLAN = 'large-floor';
const VIEWPORT = [1440, 1000];

// Everything the checks read the picture under, so a check means the same
// whatever the one before it left behind.
const BASE = {
  theta: -45, phi: 35.26, wallHeight: 1.5, cutaway: false, cutawayMode: 'exterior', cutHeight: 0.3,
  activeRoom: null, furniture: true, doors: true, build: 1, moving: false,
};

// The outline checks' conditions: one device pixel per CSS pixel, so a pixel
// read is a pixel drawn; a skin whose outline is strong and under a pixel
// wide; and the floor from directly above, where a wall's top is two parallel
// lines with nothing of its sides between them.
const OUTLINE_SKIN = 'neon';
const OUTLINE_VIEW = { theta: 0, phi: 90 };
const OUTLINE_WALLS = 5;

// The colour checks read single pixels at a scale where a wall's top is
// over a hundred pixels across, so the pixel read is far from any outline.
const SKINS = ['model', 'clay', 'blueprint', 'sketch', 'neon', 'pastel'];
const COLOUR_ZOOM = 32;
const COLOUR_SAMPLES = 5;
// A shaded colour is rounded to a byte once by the page and once by the
// graphics card, which can differ by a step; three allows for that and no more.
const COLOUR_TOLERANCE = 3;

// The alignment check's conditions: the page's three preset views and one
// more turned the other way; the fitted zoom and three wheel zooms from it,
// as multiples of the fitted scale; and how many rooms' outlines are read at
// each. A scale the page's zoom limits do not reach is read at the limit.
const ALIGN_VIEWS = [PRESETS.iso, PRESETS.bird, PRESETS.plan, { theta: 135, phi: 35.26 }];
const ALIGN_ZOOMS = [0.5, 4, 10];
const ALIGN_ROOMS = 10;
// CSS pixels: the overlay against the canvas, and the scene's own placing
// of a point against the renderer's.
const ALIGN_TOLERANCE = 1;
const POINT_TOLERANCE = 0.5;
// The highlight checks read desks at this scale, where a desk's top is
// hundreds of pixels across and its centre far from any outline.
const DESK_ZOOM = 16;

// The parity check's grid over the stage, the states it is read in (each on
// top of BASE; the fifth also focuses a room, chosen in the page), and the
// least share of the grid on which the two renderers must agree. The share
// allows for outlines and anti-aliasing at block edges, where the SVG's hit
// test and one pixel's centre may fall either side of a line.
const GRID = [40, 25];
const PARITY_STATES = [
  ['iso', { ...PRESETS.iso }],
  ['theta-135', { theta: 135 }],
  ['plan', { ...PRESETS.plan }],
  ['wall-height-2.7', { wallHeight: 2.7 }],
  ['room-cutaway', { cutaway: true, cutawayMode: 'room' }],
  ['build-0.5', { build: 0.5 }],
];
const PARITY_ROOM_LIMIT = 150;
const PARITY_SHARE = 0.98;

// The skins with a whole-picture effect and the filter the stylesheet gives
// the canvas for each, as the browser reports it; every other skin has none.
const EFFECTS = { sketch: 'url("#sketch")', neon: 'url("#glow")' };
// The hover check's path: the interaction trial's hover, at its speed, along
// each of its rows for this long, and the longest frame it may cost.
const HOVER_ROWS = [0.35, 0.5, 0.65];
const HOVER_SPEED = 600;
const HOVER_MS = 2000;
const HOVER_LONGEST_MS = 100;

// The two ways a browser can refuse the page WebGL2, as scripts run before
// the page's own. Each counts what it was asked and what it gave, so the
// check can tell the page really met the refusal. In the second the first
// request is answered, because the page's first is only a probe and the
// failure wanted is the renderer's own, after the probe has passed.
const refusal = (allowed) => `(() => {
  const real = HTMLCanvasElement.prototype.getContext;
  const count = globalThis.webgl2Requests = { asked: 0, given: 0 };
  HTMLCanvasElement.prototype.getContext = function getContext(type, ...rest) {
    if (type !== 'webgl2') return real.call(this, type, ...rest);
    count.asked += 1;
    if (count.asked > ${allowed}) return null;
    const context = real.call(this, type, ...rest);
    if (context) count.given += 1;
    return context;
  };
})()`;
const REFUSALS = [['no-webgl2', refusal(0)], ['fails-after-probe', refusal(1)]];

// Page-side source: the grid's points in client coordinates, row by row.
const GRID_POINTS = `
  const gridPoints = () => {
    const box = document.querySelector('#stage').getBoundingClientRect();
    const points = [];
    for (let row = 0; row < ${GRID[1]}; row++) {
      for (let column = 0; column < ${GRID[0]}; column++) {
        points.push([box.left + ((column + 0.5) * box.width) / ${GRID[0]}, box.top + ((row + 0.5) * box.height) / ${GRID[1]}]);
      }
    }
    return points;
  };
`;

// Page-side source of the alignment check. aligned() selects each of the
// first rooms in turn and compares the bounding box of the overlay's outline,
// as the browser places it, with the box of the same room's corners as the
// canvas's matrix places them, and the scene's placing of each corner with
// the renderer's. The worst differences are returned, never a coordinate.
const ALIGNMENT = `
  const stage = document.querySelector('#stage');
  const outlineBox = () => {
    const paths = document.querySelectorAll('#stage .overlay path');
    if (paths.length !== 1) throw new Error('the overlay holds ' + paths.length + ' outlines, not 1');
    const box = paths[0].getBBox();
    const matrix = paths[0].getScreenCTM();
    const a = new DOMPoint(box.x, box.y).matrixTransform(matrix);
    const b = new DOMPoint(box.x + box.width, box.y + box.height).matrixTransform(matrix);
    return [Math.min(a.x, b.x), Math.min(a.y, b.y), Math.max(a.x, b.x), Math.max(a.y, b.y)];
  };
  const canvasBox = (room) => {
    const points = room.polygon.map(([x, y]) => floorplan.scene.debug.clientPoint(x, y, 0.01));
    const xs = points.map((p) => p[0]);
    const ys = points.map((p) => p[1]);
    return [Math.min(...xs), Math.min(...ys), Math.max(...xs), Math.max(...ys)];
  };
  const apart = (a, b) => Math.max(...a.map((value, i) => Math.abs(value - b[i])));
  const aligned = () => {
    const worst = { box: 0, point: 0 };
    const rooms = floorplan.plan.rooms.slice(0, ${ALIGN_ROOMS});
    try {
      for (const room of rooms) {
        floorplan.scene.setSelection({ type: 'room', id: room.id });
        worst.box = Math.max(worst.box, apart(outlineBox(), canvasBox(room)));
        for (const [x, y] of room.polygon) {
          worst.point = Math.max(worst.point, apart(floorplan.clientPoint(x, y, 0.01), floorplan.scene.debug.clientPoint(x, y, 0.01)));
        }
      }
    } finally { floorplan.scene.setSelection(null); }
    return {
      rooms: rooms.length, box: worst.box, point: worst.point, ratio: devicePixelRatio, scale: d3.zoomTransform(stage).k,
      followed: document.querySelector('#stage g.viewport').getAttribute('transform') === d3.zoomTransform(stage).toString(),
    };
  };
`;

// Page-side helpers of the colour checks, as source for evaluate.
//
// plain(kinds, least) is the walls of those kinds without a thickness of
// their own, each with the middle of its longest stretch that no opening
// overlaps, longest stretch first, stretches under `least` metres left out.
// A solid wall is asked for a metre, so the point is well clear of any
// opening and of either end; the large floor's glazed screens are panels
// of 0.6 m, so glazing is asked for whatever it has. A wall's midpoint
// will not do: every outer bay of the large floor has a window there and,
// from above, the pane is the top-most thing on the wall's centre line.
//
// pixelAt(x, y, z) puts that plan point at the canvas's centre and reads the
// pixel there.
const SAMPLING = `
  const debug = floorplan.scene.debug;
  const box = document.querySelector('canvas.stage-gl').getBoundingClientRect();
  const centre = [Math.floor(box.width / 2), Math.floor(box.height / 2)];
  const plain = (kinds, least) => floorplan.plan.walls
    .filter((wall) => kinds.includes(wall.kind) && wall.thickness === undefined)
    .map((wall) => {
      const length = Math.hypot(wall.to[0] - wall.from[0], wall.to[1] - wall.from[1]);
      const along = [(wall.to[0] - wall.from[0]) / length, (wall.to[1] - wall.from[1]) / length];
      // An opening's ends are absolute coordinates on the axis the wall
      // mostly runs along, as the wall builder reads them; this is their
      // distance from the wall's start.
      const offset = (at) => (Math.abs(along[0]) > Math.abs(along[1]) ? (at - wall.from[0]) / along[0] : (at - wall.from[1]) / along[1]);
      const openings = (wall.openings ?? []).map((o) => [offset(o.a), offset(o.b)].sort((p, q) => p - q)).sort((p, q) => p[0] - q[0]);
      let best = [0, 0];
      let from = 0;
      for (const [start, end] of [...openings, [length, length]]) {
        if (start - from > best[1] - best[0]) best = [from, start];
        from = Math.max(from, end);
      }
      const t = (best[0] + best[1]) / 2 / length;
      return {
        free: best[1] - best[0],
        point: [wall.from[0] + (wall.to[0] - wall.from[0]) * t, wall.from[1] + (wall.to[1] - wall.from[1]) * t],
      };
    })
    .filter((wall) => wall.free >= least)
    .sort((a, b) => b.free - a.free);
  const pixelAt = (x, y, z) => {
    debug.setZoom({ k: ${COLOUR_ZOOM}, x: 0, y: 0 });
    const at = debug.clientPoint(x, y, z);
    debug.setZoom({ k: ${COLOUR_ZOOM}, x: centre[0] - (at[0] - box.left), y: centre[1] - (at[1] - box.top) });
    return debug.pixel(box.left + centre[0] + 0.5, box.top + centre[1] + 0.5);
  };
`;

// Runs of consecutive values above half the largest, as their lengths.
function runsOf(alphas) {
  const half = Math.max(...alphas) / 2;
  const runs = [];
  let length = 0;
  for (const alpha of [...alphas, 0]) {
    if (alpha > half) length++;
    else if (length) { runs.push(length); length = 0; }
  }
  return runs;
}

const argv = process.argv.slice(2);
let shots = null;
const flag = argv.indexOf('--screenshots');
if (flag !== -1) {
  [, shots = null] = argv.splice(flag, 2);
  if (!shots) argv.length = 0;
}
if (argv.length !== 2) {
  console.error(USAGE);
  process.exit(2);
}
const [site, output] = argv;

const debug = `http://127.0.0.1:${process.env.SPACEWEAVE_CHROME_DEBUG_PORT || 9267}`;
const version = await (await fetch(`${debug}/json/version`)).json();
const browser = await connect(version.webSocketDebuggerUrl);
let page, targetId;
try {
  ({ targetId } = await browser.call('Target.createTarget', { url: 'about:blank' }));
  const tabs = await (await fetch(`${debug}/json/list`)).json();
  page = await connect(tabs.find((tab) => tab.id === targetId).webSocketDebuggerUrl);
  const evaluate = async (expression) => {
    const result = await page.call('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description ?? result.exceptionDetails.text);
    return result.result.value;
  };
  await page.call('Page.enable');
  await page.call('Runtime.enable');

  // Loads the page afresh at a device pixel ratio. The site's own query
  // string is kept. Every check reads the WebGL renderer, which the page
  // chooses by itself; the parity check also loads the SVG renderer to
  // compare it with, by asking for it as a visitor would. `ask` false
  // expects the SVG renderer without asking: the page must fall back to it.
  const open = async (ratio, skin = 'model', wanted = 'webgl', ask = wanted === 'svg') => {
    const [width, height] = VIEWPORT;
    await page.call('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: ratio, mobile: false });
    // Through a blank page, so the floor is loaded again even when the
    // address is the one already open.
    await page.call('Page.navigate', { url: 'about:blank' });
    // Asked for before the blank page has taken over, the next navigation
    // is never answered and the trial waits for ever; an answer from the
    // blank page itself says it has.
    let blank = false;
    for (let i = 0; i < 100 && !blank; i++) {
      blank = (await evaluate('location.href').catch(() => null)) === 'about:blank';
      if (!blank) await new Promise((resolve) => setTimeout(resolve, 50));
    }
    if (!blank) throw new Error('the tab did not leave the page it was on');
    const url = new URL(site);
    url.searchParams.set('plan', PLAN);
    url.searchParams.set('skin', skin);
    if (ask) url.searchParams.set('renderer', wanted);
    await page.call('Page.navigate', { url: url.href });
    let ready = false;
    for (let i = 0; i < 300 && !ready; i++) {
      // The page being left answers until the navigation commits, so the
      // plan is checked as well.
      ready = await evaluate(`Boolean(globalThis.floorplan) && Boolean(floorplan.plan)
        && new URLSearchParams(location.search).get('plan') === ${JSON.stringify(PLAN)}
        && floorplan.state.build >= 1 && !floorplan.state.moving`).catch(() => false);
      if (!ready) await new Promise((resolve) => setTimeout(resolve, 100));
    }
    if (!ready) throw new Error(`the floor did not load at ${url.href}`);
    const renderer = await evaluate('floorplan.renderer');
    if (renderer !== wanted) throw new Error(`the page chose the ${renderer} renderer, not ${wanted}, at ${url.href}`);
  };

  // Sets the page's state and waits for the frame that draws it.
  const set = (values) => evaluate(`(async () => {
    Object.assign(floorplan.state, ${JSON.stringify(values)});
    floorplan.invalidate();
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  })()`);
  // The share of the canvas the blocks cover, whatever else is drawn round them.
  const coverage = async (values) => {
    await set({ ...BASE, ...values });
    return evaluate(`(() => {
      const debug = floorplan.scene.debug;
      debug.only = 'blocks';
      try { return debug.coverage(); } finally { debug.only = null; }
    })()`);
  };

  // Puts wall number `index` of the longest plain walls at the canvas's
  // centre at scale k and reads the device pixels on a line across it,
  // through its midpoint, from just outside one long top edge to just
  // outside the other. With `lines` the outlines are read alone; without,
  // the whole picture. The walls are the page's own, chosen there: outer or
  // inner walls with no opening at their midpoint, longest first.
  const across = (index, k, lines) => evaluate(`(() => {
    const debug = floorplan.scene.debug;
    const { walls, THICKNESS } = floorplan.plan;
    const length = (w) => Math.hypot(w.to[0] - w.from[0], w.to[1] - w.from[1]);
    // An opening's ends are absolute coordinates on the axis the wall mostly
    // runs along, not distances from its start, so the midpoint is taken on
    // that axis too.
    const middle = (w) => (Math.abs(w.to[0] - w.from[0]) > Math.abs(w.to[1] - w.from[1])
      ? (w.from[0] + w.to[0]) / 2 : (w.from[1] + w.to[1]) / 2);
    const wall = walls
      .filter((w) => (w.kind === 'exterior' || w.kind === 'interior')
        && !(w.openings ?? []).some((o) => Math.min(o.a, o.b) <= middle(w) && middle(w) <= Math.max(o.a, o.b)))
      .sort((a, b) => length(b) - length(a))[${index}];
    const box = document.querySelector('canvas.stage-gl').getBoundingClientRect();
    const z = floorplan.state.wallHeight;
    const mid = [(wall.from[0] + wall.to[0]) / 2, (wall.from[1] + wall.to[1]) / 2];
    const centre = [Math.floor(box.width / 2), Math.floor(box.height / 2)];
    debug.setZoom({ k: ${k}, x: 0, y: 0 });
    const at = debug.clientPoint(mid[0], mid[1], z);
    debug.setZoom({ k: ${k}, x: centre[0] - (at[0] - box.left), y: centre[1] - (at[1] - box.top) });
    const from = debug.clientPoint(wall.from[0], wall.from[1], z);
    const to = debug.clientPoint(wall.to[0], wall.to[1], z);
    const run = Math.hypot(to[0] - from[0], to[1] - from[1]);
    // The screen axis nearest the wall's normal; these walls lie along one.
    const step = Math.abs(to[0] - from[0]) >= Math.abs(to[1] - from[1]) ? [0, 1] : [1, 0];
    const half = (THICKNESS[wall.kind] / 2) * (run / length(wall));
    const reach = Math.ceil(half) + 6;
    const pixels = [];
    debug.only = ${lines ? "'edges'" : 'null'};
    try {
      for (let i = -reach; i <= reach; i++) {
        pixels.push(debug.pixel(box.left + centre[0] + 0.5 + i * step[0], box.top + centre[1] + 0.5 + i * step[1]));
      }
    } finally { debug.only = null; }
    return { pixels, apart: 2 * half, ratio: devicePixelRatio };
  })()`);
  // Leaves the canvas where the page's own zoom has the overlay.
  const refit = () => evaluate('floorplan.scene.fit(floorplan.state)');

  // Real input, so d3-zoom's own listeners run and the gesture is the one a
  // person makes.
  const wheel = (deltaY) => evaluate(`(() => {
    const box = document.querySelector('#stage').getBoundingClientRect();
    return { x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) };
  })()`).then((point) => page.call('Input.dispatchMouseEvent', { type: 'mouseWheel', ...point, deltaX: 0, deltaY }));
  const scale = () => evaluate("d3.zoomTransform(document.querySelector('#stage')).k");
  const mouse = (type, [x, y], extra = {}) => page.call('Input.dispatchMouseEvent', { type, x, y, ...extra });
  const click = async (point) => {
    await mouse('mouseMoved', point);
    await mouse('mousePressed', point, { button: 'left', buttons: 1, clickCount: 1 });
    await mouse('mouseReleased', point, { button: 'left', clickCount: 1 });
  };
  const key = async (name, code = name) => {
    const windowsVirtualKeyCode = { Tab: 9, Enter: 13, Escape: 27, Space: 32 }[code];
    await page.call('Input.dispatchKeyEvent', { type: 'keyDown', key: name, code, windowsVirtualKeyCode });
    await page.call('Input.dispatchKeyEvent', { type: 'keyUp', key: name, code, windowsVirtualKeyCode });
  };
  const frames = () => evaluate('new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))');
  const selection = () => evaluate('floorplan.selection ? { type: floorplan.selection.type, id: floorplan.selection.id } : null');
  // Waits until a wheel zoom has settled and its frame has been drawn.
  const settled = () => evaluate(`new Promise((resolve, reject) => {
    const began = performance.now();
    let since = null;
    const check = (now) => {
      if (!floorplan.state.moving && !document.querySelector('#stage').classList.contains('gesturing')) {
        since ??= now;
        if (now - since >= ${2 * SETTLE_MS}) return resolve(true);
      } else since = null;
      if (performance.now() - began > 10000) return reject(new Error('the zoom did not settle within 10 s'));
      requestAnimationFrame(check);
    };
    requestAnimationFrame(check);
  })`);
  // Wheel-zooms to a scale and waits for the picture to settle. How far one
  // wheel step zooms depends on the display, so each step is sized from what
  // the last one did; a step that changes nothing has met the page's limit.
  const zoomTo = async (target) => {
    let gain = 0.002;
    let k = await scale();
    for (let step = 0; step < 8 && Math.abs(Math.log2(target / k)) > 0.05; step++) {
      const deltaY = -Math.log2(target / k) / gain;
      await wheel(deltaY);
      await settled();
      const next = await scale();
      if (next === k) break;
      gain = Math.log2(next / k) / -deltaY;
      k = next;
    }
    return k;
  };

  const notes = {};
  const checks = [
    // The drawing buffer is the stage's box in device pixels, and the canvas
    // lies exactly under the stage, at ratios 1 and 2.
    ['canvas-size', async () => {
      const sizes = [];
      for (const ratio of [1, 2]) {
        await open(ratio);
        sizes.push(await evaluate(`(() => {
          const canvas = document.querySelector('canvas.stage-gl');
          const stage = document.querySelector('#stage');
          const a = canvas.getBoundingClientRect(), b = stage.getBoundingClientRect();
          return {
            ratio: devicePixelRatio, canvas: [canvas.width, canvas.height], stage: [stage.clientWidth, stage.clientHeight],
            under: canvas.nextElementSibling === stage,
            sameBox: a.left === b.left && a.top === b.top && a.width === b.width && a.height === b.height,
          };
        })()`));
      }
      notes['canvas-size'] = sizes.map(({ ratio, canvas, stage }) => ({ ratio, canvas, stage }));
      return sizes.every((s, i) => s.ratio === [1, 2][i] && s.under && s.sameBox && s.stage[0] > 0 && s.stage[1] > 0
        && s.canvas[0] === s.stage[0] * s.ratio && s.canvas[1] === s.stage[1] * s.ratio);
    }],
    // The picture follows the build, the wall height, the cutaway and a turn.
    ['coverage', async () => {
      await open(1);
      const read = {
        unbuilt: await coverage({ build: 0 }),
        built: await coverage({ build: 1 }),
        low: await coverage({ wallHeight: 0.3 }),
        high: await coverage({ wallHeight: 3 }),
        cut: await coverage({ wallHeight: 3, cutaway: true, cutHeight: 0 }),
        turned: await coverage({ theta: BASE.theta + 360 }),
        again: await coverage({}),
      };
      notes.coverage = read;
      return read.unbuilt === 0 && read.built > 0 && read.high > read.low && read.cut < read.high
        && read.turned === read.built && read.again === read.built;
    }],
    // The events are waited for: the browser reports a loss and a restore a
    // little after it is asked for them, and the renderer's own listeners,
    // added first, have run by the time these do.
    ['context-restore', async () => {
      await open(1);
      const before = await coverage({});
      const during = await evaluate(`(async () => {
        const canvas = document.querySelector('canvas.stage-gl');
        const event = (name, act) => new Promise((resolve, reject) => {
          canvas.addEventListener(name, resolve, { once: true });
          setTimeout(() => reject(new Error('no ' + name + ' event within 5 s')), 5000);
          act();
        });
        await event('webglcontextlost', () => floorplan.scene.debug.loseContext());
        const lost = canvas.getContext('webgl2').isContextLost();
        // A frame asked for while the context is lost must not throw.
        floorplan.invalidate();
        await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
        await event('webglcontextrestored', () => floorplan.scene.debug.restoreContext());
        return { lost, restored: !canvas.getContext('webgl2').isContextLost() };
      })()`);
      const after = await coverage({});
      notes['context-restore'] = { before, after, ...during };
      return during.lost && during.restored && before > 0 && after === before;
    }],
    // A line is as many device pixels wide at a zoom of 32 as at 8: each of
    // a wall's two long top edges is a run of one or two pixels (the skin's
    // 0.8 is drawn one wide, and anti-aliasing can share it between two).
    ['outline-width', async () => {
      await open(1, OUTLINE_SKIN);
      await set({ ...BASE, ...OUTLINE_VIEW });
      const read = [];
      try {
        for (let index = 0; index < OUTLINE_WALLS; index++) {
          const wall = { runs: [], apart: [] };
          for (const k of [8, 32]) {
            const line = await across(index, k, true);
            if (line.ratio !== 1) throw new Error(`the device pixel ratio is ${line.ratio}, not 1`);
            wall.runs.push(runsOf(line.pixels.map((pixel) => pixel[3])));
            wall.apart.push(Math.round(line.apart));
          }
          read.push(wall);
        }
      } finally { await refit(); }
      notes['outline-width'] = read;
      return read.every(({ runs: [near, far], apart }) => apart.every((gap) => gap >= 32)
        && near.length === 2 && far.length === 2
        && near.every((length, i) => (length === 1 || length === 2) && length === far[i]));
    }],
    // A wall's top outline is drawn over the wall's own top face: the pixel
    // on the line is nearer the skin's outline colour than the face's middle
    // is. The line is found with the outlines alone, then read in the whole
    // picture.
    ['outline-depth', async () => {
      await open(1, OUTLINE_SKIN);
      await set({ ...BASE, ...OUTLINE_VIEW });
      const edge = await evaluate(`(() => {
        const { r, g, b } = d3.color(getComputedStyle(document.querySelector('.stage-wrap')).getPropertyValue('--edge').trim()).rgb();
        return [r, g, b];
      })()`);
      const from = (pixel) => Math.hypot(...edge.map((channel, i) => channel - pixel[i]));
      const read = [];
      try {
        for (let index = 0; index < OUTLINE_WALLS; index++) {
          const lines = (await across(index, 16, true)).pixels.map((pixel) => pixel[3]);
          const half = Math.max(...lines) / 2;
          // The first line's pixel nearest the wall's middle, so the pixel
          // read lies over the face and not beside the wall.
          let on = lines.findIndex((alpha) => alpha > half);
          while (lines[on + 1] > half) on++;
          const picture = (await across(index, 16, false)).pixels;
          const face = picture[(picture.length - 1) / 2];
          read.push({ line: Math.round(from(picture[on])), face: Math.round(from(face)), faceAlpha: face[3] });
        }
      } finally { await refit(); }
      notes['outline-depth'] = read;
      return read.filter(({ line, face, faceAlpha }) => faceAlpha === 255 && line < face).length >= OUTLINE_WALLS - 1;
    }],
    // On every skin a wall's top is the skin's wall cap colour and a room's
    // floor is the colour the skin gives that room. The expected colours are
    // worked out in the page from the stylesheet and the palette the picture
    // was drawn with, by the functions the SVG renderer uses.
    ['skin-colours', async () => {
      const read = [];
      let complete = true;
      for (const skin of SKINS) {
        await open(1, skin);
        await set({ ...BASE, ...OUTLINE_VIEW, furniture: false, labels: false, glass: true });
        try {
          const got = await evaluate(`(async () => {
            ${SAMPLING}
            const { spaceFill, isZone } = await import(new URL('js/spaces.js', location.href));
            const { centroid } = await import(new URL('js/geometry.js', location.href));
            const bytes = (css) => { const { r, g, b } = d3.color(css).rgb(); return [Math.round(r), Math.round(g), Math.round(b), 255]; };
            const cap = bytes(getComputedStyle(document.querySelector('.stage-wrap')).getPropertyValue('--wall-cap').trim());
            const walls = plain(['exterior', 'interior'], 1).slice(0, ${COLOUR_SAMPLES})
              .map((wall) => ({ got: pixelAt(...wall.point, floorplan.state.wallHeight), want: cap }));
            const rooms = floorplan.plan.rooms.filter((room) => !isZone(room) && room.floor !== 'tile').slice(0, ${COLOUR_SAMPLES})
              .map((room) => ({
                got: pixelAt(...(room.label ?? centroid(room.polygon)), 0),
                want: bytes(spaceFill(room, debug.palette, (a, b, t) => d3.interpolateRgb(a, b)(t))),
              }));
            return { ratio: devicePixelRatio, skin: document.querySelector('.stage-wrap').dataset.skin, walls, rooms };
          })()`);
          if (got.ratio !== 1) throw new Error(`the device pixel ratio is ${got.ratio}, not 1`);
          if (got.skin !== skin) throw new Error(`the page shows the ${got.skin} skin, not ${skin}`);
          const off = (samples) => samples.map(({ got: pixel, want }) => Math.max(...want.map((channel, i) => Math.abs(channel - pixel[i]))));
          const walls = off(got.walls);
          const rooms = off(got.rooms);
          complete &&= walls.length === COLOUR_SAMPLES && rooms.length === COLOUR_SAMPLES;
          read.push({ skin, wallCap: got.walls[0].want, walls, rooms, distinctRooms: new Set(got.rooms.map(({ want }) => want.join())).size });
        } finally { await refit(); }
      }
      notes['skin-colours'] = read;
      return complete && read.length === SKINS.length
        && read.every(({ walls, rooms }) => [...walls, ...rooms].every((worst) => worst <= COLOUR_TOLERANCE));
    }],
    // The glazing toggle changes the pixel over a glass wall and leaves the
    // pixel over a solid wall as it was.
    ['glazing', async () => {
      await open(1);
      const view = { ...BASE, ...OUTLINE_VIEW, furniture: false, labels: false };
      const read = (glass) => set({ ...view, glass }).then(() => evaluate(`(() => {
        ${SAMPLING}
        const z = floorplan.state.wallHeight;
        const panes = plain(['glass'], 0);
        return {
          ratio: devicePixelRatio, glassWalls: floorplan.plan.walls.filter((wall) => wall.kind === 'glass').length,
          glass: pixelAt(...panes[0].point, z), solid: pixelAt(...plain(['exterior', 'interior'], 1)[0].point, z),
        };
      })()`));
      let on, off;
      try {
        on = await read(true);
        off = await read(false);
      } finally {
        await set({ ...view, glass: true });
        await refit();
      }
      if (on.ratio !== 1) throw new Error(`the device pixel ratio is ${on.ratio}, not 1`);
      const same = (a, b) => a.every((channel, i) => channel === b[i]);
      notes.glazing = { glassWalls: on.glassWalls, glassOn: on.glass, glassOff: off.glass, solidOn: on.solid, solidOff: off.solid };
      return on.glassWalls >= 20 && !same(on.glass, off.glass) && same(on.solid, off.solid) && on.solid[3] === 255;
    }],
    // The SVG is the overlay and the unpainted focus targets alone: no layer
    // of the floor is left in it for the canvas to be drawn twice over. Its
    // defs hold the two effect filters and paint nothing.
    ['overlay-only', async () => {
      await open(1);
      const read = await evaluate(`({
        floor: document.querySelectorAll('#stage .solids, #stage .floors, #stage .base, #stage .tiles, #stage .shadow, #stage .hover-fill').length,
        children: [...document.querySelectorAll('#stage > *')].map((node) => node.tagName + '.' + node.getAttribute('class')),
        defs: [...document.querySelectorAll('#stage > defs > *')].map((node) => node.id).join(),
        layers: [...document.querySelectorAll('#stage > g.viewport > *')].map((node) => node.getAttribute('class')),
        labels: document.querySelectorAll('#stage .labels text').length,
      })`);
      notes['overlay-only'] = read;
      return read.floor === 0 && read.children.join() === 'defs.null,g.viewport' && read.defs === 'sketch,glow'
        && read.layers.join() === 'overlay,edit-overlay,labels,targets' && read.labels > 0;
    }],
    // The highlighted room's outline, drawn by the browser from the SVG, lies
    // where the canvas's own matrix puts that room: at rest at four views and
    // four scales, and in the middle of a wheel zoom, at ratios 1 and 2.
    // Labels and the editor's outline are in the same group and use the same
    // projection, so the room outline stands for the overlay.
    ['overlay-alignment', async () => {
      const read = [];
      let ok = true;
      for (const ratio of [1, 2]) {
        await open(ratio);
        for (const view of ALIGN_VIEWS) {
          await set({ ...BASE, ...view });
          await refit();
          await settled();
          const fitted = await scale();
          const scales = [];
          for (const target of [fitted, ...ALIGN_ZOOMS.map((times) => fitted * times)]) {
            const reached = await zoomTo(target);
            const at = await evaluate(`(() => { ${ALIGNMENT} return aligned(); })()`);
            scales.push({ times: Math.round((reached / fitted) * 100) / 100, box: at.box, point: at.point });
            // A scale short of the one asked for is the zoom's limit: one
            // more step must leave it where it is.
            let limit = true;
            if (Math.abs(Math.log2(target / reached)) > 0.05) {
              await wheel(target > reached ? -200 : 200);
              await settled();
              limit = (await scale()) === reached;
            }
            ok &&= limit && at.ratio === ratio && at.rooms === ALIGN_ROOMS && at.followed && at.scale === reached
              && at.box <= ALIGN_TOLERANCE && at.point <= POINT_TOLERANCE;
          }
          ok &&= new Set(scales.map(({ times }) => times)).size === scales.length;
          read.push({ ratio, view, scales });
        }

        // In the middle of a gesture: two frames after a wheel step, before
        // the picture has settled, the SVG has not been moved as a layer and
        // its viewport group already carries the zoom the canvas was drawn
        // at. The read is made in the page, in the second frame itself. A
        // read that came too late (a stalled machine) proves nothing either
        // way and is made again.
        await set({ ...BASE, ...ALIGN_VIEWS[0] });
        await refit();
        await settled();
        let during = null;
        for (let attempt = 0; attempt < 3 && !(during?.elapsed < SETTLE_MS && during?.gesturing); attempt++) {
          await settled();
          const before = await scale();
          await evaluate(`(() => {
            ${ALIGNMENT}
            const room = floorplan.plan.rooms[0];
            floorplan.scene.setSelection({ type: 'room', id: room.id });
            globalThis.__duringGesture = new Promise((resolve) => {
              document.addEventListener('wheel', () => {
                const began = performance.now();
                requestAnimationFrame(() => requestAnimationFrame(() => resolve({
                  elapsed: performance.now() - began,
                  gesturing: stage.classList.contains('gesturing'),
                  layer: stage.classList.contains('moving-layer'),
                  inline: stage.style.transform,
                  followed: document.querySelector('#stage g.viewport').getAttribute('transform') === d3.zoomTransform(stage).toString(),
                  scale: d3.zoomTransform(stage).k,
                  box: apart(outlineBox(), canvasBox(room)),
                })));
              }, { once: true, capture: true });
            });
          })()`);
          await wheel(-120);
          during = await evaluate('globalThis.__duringGesture');
          during.zoomed = during.scale !== before;
          await settled();
          await evaluate('floorplan.scene.setSelection(null)');
        }
        const { elapsed, gesturing, layer, inline, followed, zoomed, box } = during;
        read.push({ ratio, during: { elapsedMs: Math.round(elapsed), gesturing, layer, inline, followed, zoomed, box } });
        ok &&= elapsed < SETTLE_MS && gesturing && !layer && inline === '' && followed && zoomed && box <= ALIGN_TOLERANCE;
        await refit();
      }
      notes['overlay-alignment'] = read;
      return ok && read.length === 2 * (ALIGN_VIEWS.length + 1);
    }],
    // A selection reaches the pixels: a selected room's floor is tinted on
    // the canvas by the one frame the selection asks for, a selected desk
    // changes colour and no other does, and with every item selected a desk
    // is the colour the SVG renderer gives a selected face, with the whole
    // selection outlined by one element.
    ['highlight', async () => {
      await open(1);
      const read = {};
      try {
        await set({ ...BASE, ...PRESETS.plan, furniture: false });
        await refit();
        await settled();
        read.room = await evaluate(`(async () => {
          const debug = floorplan.scene.debug;
          const { centroid } = await import(new URL('js/geometry.js', location.href));
          const frames = () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
          const [chosen, other] = floorplan.plan.rooms;
          const at = (room) => { const [x, y] = room.label ?? centroid(room.polygon); return debug.clientPoint(x, y, 0); };
          const pixels = () => ({ chosen: debug.pixel(...at(chosen)), other: debug.pixel(...at(other)) });
          const before = pixels();
          const draws = debug.counters.draws;
          floorplan.scene.setSelection({ type: 'room', id: chosen.id });
          await frames();
          // Counted before any pixel is read, because a read draws.
          const drawn = debug.counters.draws - draws;
          const after = pixels();
          floorplan.scene.setSelection(null);
          await frames();
          const { r, g, b } = d3.color(debug.palette.accent).rgb();
          return { ratio: devicePixelRatio, drawn, before, after, cleared: pixels(), accent: [r, g, b] };
        })()`);

        await set({ ...BASE, ...PRESETS.plan, furniture: true });
        read.desks = await evaluate(`(async () => {
          const debug = floorplan.scene.debug;
          const { selectedFill } = await import(new URL('js/render.js', location.href));
          const frames = () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
          const box = document.querySelector('canvas.stage-gl').getBoundingClientRect();
          const centre = [Math.floor(box.width / 2), Math.floor(box.height / 2)];
          const items = floorplan.plan.furniture;
          const desks = items.map((item, index) => ({ item, id: 'desk-' + index })).filter(({ item }) => item.type === 'desk').slice(0, 2);
          // Puts the middle of a desk's top at the canvas's centre and reads
          // the pixel there.
          const top = ({ item }) => {
            const z = item.h ?? 0.75;
            debug.setZoom({ k: ${DESK_ZOOM}, x: 0, y: 0 });
            const at = debug.clientPoint(item.x, item.y, z);
            debug.setZoom({ k: ${DESK_ZOOM}, x: centre[0] - (at[0] - box.left), y: centre[1] - (at[1] - box.top) });
            return debug.pixel(box.left + centre[0] + 0.5, box.top + centre[1] + 0.5);
          };
          const tops = () => desks.map(top);
          const before = tops();
          floorplan.scene.setSelection({ type: 'desk', id: desks[0].id });
          await frames();
          const selected = tops();
          floorplan.scene.setSelection(null);
          await frames();
          const cleared = tops();
          floorplan.scene.setEditSelection(items.map((item, index) => item.id ?? index));
          await frames();
          const all = tops();
          const outlines = document.querySelectorAll('.edit-overlay path.footprint').length;
          floorplan.scene.setEditSelection([]);
          await frames();
          const hex = (pixel) => '#' + pixel.slice(0, 3).map((v) => v.toString(16).padStart(2, '0')).join('');
          const { r, g, b } = d3.color(selectedFill(hex(before[0]))).rgb();
          const accent = d3.color(debug.palette.accent).rgb();
          return {
            ratio: devicePixelRatio, desks: desks.length, before, selected, cleared, all, outlines,
            outlinesAfter: document.querySelectorAll('.edit-overlay path.footprint').length,
            unselected: tops(), wanted: [r, g, b, 255], accent: [accent.r, accent.g, accent.b],
          };
        })()`);
      } finally {
        await set({ ...BASE });
        await refit();
      }
      notes.highlight = read;
      const { room, desks } = read;
      if (room.ratio !== 1 || desks.ratio !== 1) throw new Error('the device pixel ratio is not 1');
      const same = (a, b) => a.every((channel, i) => channel === b[i]);
      const near = (a, b) => a.every((channel, i) => Math.abs(channel - b[i]) <= COLOUR_TOLERANCE);
      // What a colour becomes when the accent is laid over it at a strength.
      const towards = (pixel, accent, strength) => [...accent.map((channel, i) => pixel[i] + (channel - pixel[i]) * strength), 255];
      const [first, second] = [0, 1].map((i) => ({
        before: desks.before[i], selected: desks.selected[i], cleared: desks.cleared[i], all: desks.all[i], unselected: desks.unselected[i],
      }));
      return room.drawn >= 1
        && !same(room.before.chosen, room.after.chosen) && same(room.before.other, room.after.other)
        && near(room.after.chosen, towards(room.before.chosen, room.accent, 0.22))
        && same(room.before.chosen, room.cleared.chosen) && room.before.chosen[3] === 255
        && desks.desks === 2 && first.before[3] === 255
        && !same(first.before, first.selected) && same(second.before, second.selected)
        && near(first.selected, towards(first.before, desks.accent, 0.55))
        && same(first.before, first.cleared)
        && near(first.all, desks.wanted) && !same(first.all, first.before)
        && desks.outlines === 1 && desks.outlinesAfter === 0 && same(first.before, first.unselected);
    }],
    // What is under a point is the same thing whichever renderer is asked:
    // the SVG renderer's answer is the browser's own hit test of its paths,
    // the WebGL renderer's is one pixel of reference numbers. Both are read
    // on the same grid, in the same window, in six states.
    ['pick-parity', async () => {
      const record = async (renderer) => {
        await open(2, 'model', renderer);
        const states = [];
        for (const [name, values] of PARITY_STATES) {
          const room = values.cutawayMode === 'room' ? await evaluate(`(async () => {
            const { polygonArea } = await import(new URL('js/geometry.js', location.href));
            const sized = floorplan.plan.rooms.map((room) => ({ id: room.id, area: polygonArea(room.polygon) }))
              .filter((room) => room.area < ${PARITY_ROOM_LIMIT}).sort((a, b) => b.area - a.area);
            return sized[0].id;
          })()`) : null;
          await set({ ...BASE, ...values, activeRoom: room });
          await refit();
          await frames();
          states.push(await evaluate(`(() => {
            ${GRID_POINTS}
            return {
              renderer: floorplan.renderer, ratio: devicePixelRatio, scale: d3.zoomTransform(document.querySelector('#stage')).k,
              stage: (({ left, top, width, height }) => [left, top, width, height])(document.querySelector('#stage').getBoundingClientRect()),
              picks: gridPoints().map(([x, y]) => { const { itemId, deskId, roomId } = floorplan.scene.pick(x, y); return [itemId, deskId, roomId]; }),
            };
          })()`));
        }
        return states;
      };
      const svg = await record('svg');
      const webgl = await record('webgl');
      await set({ ...BASE });
      await refit();
      const read = PARITY_STATES.map(([name], i) => {
        const [a, b] = [svg[i], webgl[i]];
        const differing = a.picks.flatMap((pick, at) => (pick.join('|') === b.picks[at].join('|') ? [] : [at]));
        // Never written to the output; printed for the report a shortfall asks for.
        if (1 - differing.length / a.picks.length < PARITY_SHARE) {
          console.error(`pick-parity ${name}: differing grid points (row:column) ${differing.map((at) => `${Math.floor(at / GRID[0])}:${at % GRID[0]}`).join(' ')}`);
        }
        const count = (picks, slot) => picks.filter((pick) => pick[slot] !== null).length;
        return {
          state: name, points: a.picks.length, equal: a.picks.length - differing.length,
          share: 1 - differing.length / a.picks.length,
          sameWindow: a.renderer === 'svg' && b.renderer === 'webgl' && a.ratio === b.ratio && a.scale === b.scale
            && a.stage.join() === b.stage.join() && a.picks.length === b.picks.length,
          svg: { items: count(a.picks, 0), desks: count(a.picks, 1), rooms: count(a.picks, 2) },
          webgl: { items: count(b.picks, 0), desks: count(b.picks, 1), rooms: count(b.picks, 2) },
        };
      });
      notes['pick-parity'] = read;
      // The grid must have found something of each kind, or agreement would
      // be two renderers agreeing on nothing.
      return read.length === PARITY_STATES.length && read.every((state) => state.points === GRID[0] * GRID[1] && state.sameWindow
        && state.share >= PARITY_SHARE && state.svg.rooms > 0 && state.webgl.rooms > 0)
        && read[0].svg.items > 0 && read[0].webgl.items > 0 && read[0].svg.desks > 0 && read[0].webgl.desks > 0;
    }],
    // Real pointer input on the stage: a hover tints the room on the canvas
    // by a frame nobody asked for, clicks select and clear, a pan selects
    // nothing, and a click lands even while a wheel zoom is still settling.
    ['pointer', async () => {
      await open(1);
      await set({ ...BASE });
      await refit();
      await settled();
      // Points the grid finds, each with the stage itself on top (not a
      // toolbar) and the same answer one grid step to either side, so a
      // pointer that lands a pixel off still lands on the same thing. A
      // desk is too small for that at this scale and is taken as found.
      const found = await evaluate(`(() => {
        ${GRID_POINTS}
        const stage = document.querySelector('#stage');
        const points = gridPoints();
        const picks = points.map(([x, y]) => (document.elementFromPoint(x, y) === stage ? floorplan.scene.pick(x, y) : null));
        const steady = (at, same) => at % ${GRID[0]} > 0 && at % ${GRID[0]} < ${GRID[0] - 1}
          && [picks[at - 1], picks[at], picks[at + 1]].every((pick) => pick && same(pick));
        const room = picks.findIndex((pick, at) => pick && pick.roomId !== null && steady(at, (p) => p.roomId === pick.roomId));
        const empty = picks.findIndex((pick, at) => steady(at, (p) => p.itemId === null && p.roomId === null));
        const desk = picks.findIndex((pick) => pick && pick.deskId !== null);
        const box = stage.getBoundingClientRect();
        return {
          ratio: devicePixelRatio, room: points[room], empty: points[empty], desk: points[desk],
          roomId: picks[room]?.roomId, deskId: picks[desk]?.deskId,
          roomName: floorplan.plan.rooms.find((r) => r.id === picks[room]?.roomId)?.name,
          outside: [box.right + 40, box.top + box.height / 2],
        };
      })()`);
      if (found.ratio !== 1) throw new Error(`the device pixel ratio is ${found.ratio}, not 1`);
      if (!found.room || !found.empty || !found.desk) throw new Error('the grid found no room, no desk or no empty point');
      const read = {};
      const pixelAt = ([x, y]) => evaluate(`floorplan.scene.debug.pixel(${x}, ${y})`);
      const shown = () => evaluate(`({
        draws: floorplan.scene.debug.counters.draws,
        tooltip: document.querySelector('#tooltip').hidden ? null : document.querySelector('#tooltip strong').textContent,
        outlines: document.querySelectorAll('#stage .overlay path').length,
        over: document.querySelector('#stage').dataset.over ?? null,
      })`);

      // Hover. The pixel reads draw, so the draw count is taken after the
      // first read and before the second.
      await mouse('mouseMoved', found.outside);
      await frames();
      const before = await pixelAt(found.room);
      const idle = await shown();
      await mouse('mouseMoved', found.room);
      await frames();
      const over = await shown();
      const during = await pixelAt(found.room);
      await mouse('mouseMoved', found.outside);
      await frames();
      const left = await shown();
      const after = await pixelAt(found.room);
      read.hover = {
        before, during, after, drawn: over.draws - idle.draws, tooltip: over.tooltip === found.roomName, outlines: over.outlines,
        over: over.over, tooltipAfter: left.tooltip, outlinesAfter: left.outlines, overAfter: left.over,
      };

      // Clicks.
      await click(found.room);
      read.room = await selection();
      await click(found.desk);
      read.desk = await selection();
      await click(found.desk);
      read.deskAgain = await selection();
      await click(found.desk);
      read.deskOnceMore = await selection();
      await click(found.empty);
      read.empty = await selection();

      // A pan that starts on a desk selects nothing: the browser's click at
      // its end is swallowed by the zoom behaviour before it is picked.
      const panned = () => evaluate("d3.zoomTransform(document.querySelector('#stage')).x");
      const from = await panned();
      await mouse('mouseMoved', found.desk);
      await mouse('mousePressed', found.desk, { button: 'left', buttons: 1, clickCount: 1 });
      await mouse('mouseMoved', [found.desk[0] + 30, found.desk[1] + 15], { button: 'left', buttons: 1 });
      await mouse('mouseReleased', [found.desk[0] + 30, found.desk[1] + 15], { button: 'left', clickCount: 1 });
      await frames();
      read.pan = { selection: await selection(), moved: (await panned()) - from };

      // A click straight after a wheel step, while the zoom is still
      // settling. The wheel is at the desk's own point, which a zoom about
      // the pointer leaves where it is. It is made twice over. First with
      // the mouse: the press arrives while the stage is gesturing, and the
      // zoom behaviour ends the gesture on the release, so the click that
      // follows finds the class already gone. Then with a click event sent
      // by itself, which is the only way one arrives while the class is
      // still set. Both must select the desk. A press that came after the
      // picture had settled (a stalled machine) proves nothing and is made
      // again.
      const [x, y] = found.desk;
      // The fitted picture again, where the points were found, and nothing selected.
      const rest = async () => {
        await refit();
        await settled();
        await click(found.empty);
      };
      let wheel = null;
      for (let attempt = 0; attempt < 3 && !wheel?.pressedGesturing; attempt++) {
        await rest();
        await evaluate(`(() => {
          const stage = document.querySelector('#stage');
          globalThis.__afterWheel = {};
          for (const type of ['mousedown', 'click']) {
            document.addEventListener(type, () => { globalThis.__afterWheel[type] = stage.classList.contains('gesturing'); }, { once: true, capture: true });
          }
        })()`);
        await mouse('mouseMoved', found.desk);
        await page.call('Input.dispatchMouseEvent', { type: 'mouseWheel', x, y, deltaX: 0, deltaY: -20 });
        await new Promise((resolve) => setTimeout(resolve, 50));
        await mouse('mousePressed', found.desk, { button: 'left', buttons: 1, clickCount: 1 });
        await mouse('mouseReleased', found.desk, { button: 'left', clickCount: 1 });
        const seen = await evaluate('globalThis.__afterWheel');
        wheel = { pressedGesturing: seen.mousedown, clickedGesturing: seen.click, selection: await selection() };
        await settled();
      }
      read.wheel = wheel;
      await rest();
      read.wheelClick = await evaluate(`(async () => {
        const stage = document.querySelector('#stage');
        const at = { bubbles: true, cancelable: true, view: window, clientX: ${x}, clientY: ${y} };
        stage.dispatchEvent(new WheelEvent('wheel', { ...at, deltaY: -20 }));
        await new Promise((resolve) => setTimeout(resolve, 50));
        const gesturing = stage.classList.contains('gesturing');
        stage.dispatchEvent(new MouseEvent('click', at));
        return { gesturing, selection: floorplan.selection ? { type: floorplan.selection.type, id: floorplan.selection.id } : null };
      })()`);
      await settled();
      await rest();
      await mouse('mouseMoved', found.outside);
      notes.pointer = read;

      const same = (a, b) => a.every((channel, i) => channel === b[i]);
      const { hover } = read;
      return hover.drawn >= 1 && hover.tooltip && hover.outlines === 1 && hover.over === 'room'
        && !same(hover.before, hover.during) && same(hover.before, hover.after)
        && hover.tooltipAfter === null && hover.outlinesAfter === 0 && hover.overAfter === null
        && read.room?.type === 'room' && read.room.id === found.roomId
        && read.desk?.type === 'desk' && read.desk.id === found.deskId && read.deskAgain === null
        && read.deskOnceMore?.type === 'desk' && read.empty === null
        && read.pan.selection === null && Math.round(read.pan.moved) === 30
        && wheel.pressedGesturing === true && wheel.selection?.type === 'desk' && wheel.selection.id === found.deskId
        && read.wheelClick.gesturing === true && read.wheelClick.selection?.type === 'desk' && read.wheelClick.selection.id === found.deskId;
    }],
    // The keyboard reaches rooms and desks through the focus targets: one
    // per desk that is drawn, Tab from one to the next, Enter and Space to
    // select and clear, and Escape left to an open dialog.
    ['keyboard', async () => {
      await open(1);
      await set({ ...BASE });
      await refit();
      await settled();
      const targets = () => evaluate("document.querySelectorAll('#stage [data-desk-target]').length");
      const pressed = (selector) => evaluate(`document.querySelector(${JSON.stringify(selector)})?.getAttribute('aria-pressed') ?? null`);
      const read = { desks: await evaluate("floorplan.plan.furniture.filter((item) => item.type === 'desk').length"), shown: await targets() };
      read.accessible = await evaluate(`[...document.querySelectorAll('#stage .targets path')].every((node) => node.getAttribute('role') === 'button'
        && node.getAttribute('tabindex') === '0' && node.getAttribute('aria-pressed') === 'false' && node.getAttribute('aria-label')
        && node.getAttribute('d'))`);
      read.rooms = await evaluate("document.querySelectorAll('#stage [data-room-id]').length === floorplan.plan.rooms.length");
      await set({ ...BASE, furniture: false });
      read.hidden = await targets();
      await set({ ...BASE });
      read.shownAgain = await targets();

      const [first, second] = await evaluate("[...document.querySelectorAll('#stage [data-desk-target]')].slice(0, 2).map((node) => node.dataset.deskId)");
      const target = (id) => `#stage [data-desk-target][data-desk-id="${id}"]`;
      await evaluate(`document.querySelector(${JSON.stringify(target(first))}).focus()`);
      await key('Tab');
      read.tabbed = await evaluate(`document.activeElement === document.querySelector(${JSON.stringify(target(second))})`);
      await key('Enter');
      read.enter = { selection: await selection(), pressed: await pressed(target(second)), marked: await evaluate("[...document.querySelectorAll('#stage .desk-selected')].map((node) => node.dataset.deskId)") };
      await key(' ', 'Space');
      read.space = { selection: await selection(), pressed: await pressed(target(second)) };

      // Escape belongs to an open dialog, which closes on it; the selection
      // behind the dialog stays.
      await key('Enter');
      await evaluate(`(() => {
        const dialog = document.createElement('dialog');
        dialog.id = 'trial-dialog';
        dialog.append(Object.assign(document.createElement('button'), { textContent: 'Close' }));
        document.body.append(dialog);
        dialog.showModal();
      })()`);
      await key('Escape');
      read.dialog = { selection: await selection(), open: await evaluate("document.querySelector('#trial-dialog').open") };
      await evaluate("(() => { const dialog = document.querySelector('#trial-dialog'); if (dialog.open) dialog.close(); dialog.remove(); })()");
      await key('Escape');
      read.escape = { selection: await selection(), pressed: await pressed(target(second)) };

      const room = await evaluate(`(() => {
        const node = document.querySelector('#stage [data-room-id]');
        node.focus();
        return { id: node.dataset.roomId, focused: document.activeElement === node };
      })()`);
      await key('Enter');
      read.room = { focused: room.focused, selection: await selection(), pressed: await pressed('#stage [data-room-id]') };
      await evaluate('document.activeElement?.blur()');
      await click(await evaluate("(({ left, top }) => [left + 3, top + 3])(document.querySelector('#stage').getBoundingClientRect())"));
      notes.keyboard = read;

      return read.desks > 0 && read.shown === read.desks && read.hidden === 0 && read.shownAgain === read.desks
        && read.accessible && read.rooms && read.tabbed
        && read.enter.selection?.type === 'desk' && read.enter.selection.id === second && read.enter.pressed === 'true'
        && read.enter.marked.join() === second
        && read.space.selection === null && read.space.pressed === 'false'
        && read.dialog.selection?.type === 'desk' && read.dialog.selection.id === second
        && read.escape.selection === null && read.escape.pressed === 'false'
        && room.focused && read.room.selection?.type === 'room' && String(read.room.selection.id) === room.id && read.room.pressed === 'true';
    }],
    // A move through the scene, as the editor makes one, reaches the card as
    // that item's own bytes: its vertices and its outline records, one write
    // each, and nothing else.
    ['drag-uploads', async () => {
      await open(1);
      await set({ ...BASE });
      const read = await evaluate(`(async () => {
        const { debug } = floorplan.scene;
        const items = floorplan.plan.furniture;
        const index = items.findIndex((item) => item.type === 'desk');
        const key = items[index].id ?? index;
        const frame = () => new Promise((resolve) => requestAnimationFrame(resolve));
        // One move through the scene, then the numbers the move cost.
        const move = async (next) => {
          const before = { ...debug.counters };
          floorplan.scene.setFurniture(next, new Set([key]));
          floorplan.invalidate();
          await frame();
          const after = { ...debug.counters };
          return {
            uploads: after.geometryUploads - before.geometryUploads, bytes: after.geometryBytes - before.geometryBytes,
            draws: after.draws - before.draws, states: after.stateUploads - before.stateUploads,
          };
        };
        const bytes = debug.itemBytes(key);
        const out = { found: index >= 0, bytes };
        out.moved = await move(items.map((item, i) => (i === index ? { ...item, x: item.x + 0.5 } : item)));
        out.back = await move(items);
        out.unknown = debug.itemBytes('no such item');
        return out;
      })()`);
      notes['drag-uploads'] = read;
      const cost = read.bytes && read.bytes.vertex + read.bytes.edge;
      return read.found && Boolean(read.bytes) && read.bytes.vertex > 0 && read.bytes.edge > 0 && read.unknown === null
        && [read.moved, read.back].every((one) => one.uploads === 2 && one.bytes === cost && one.draws >= 1 && one.states === 0);
    }],
    // A skin's whole-picture effect is the canvas's CSS filter while the
    // picture is still and is gone for as long as it moves, whatever moves
    // it: a view tween, the build, a wheel zoom, a drag pan, a slider and a
    // drag in the layout editor. Each reading also says whether the page
    // called the picture moving, so "no filter" on a skin that never has
    // one still proves the movement was seen.
    ['effects-at-rest', async () => {
      const look = `({
        filter: getComputedStyle(document.querySelector('.stage-gl')).filter,
        moving: document.querySelector('.stage-wrap').classList.contains('moving'),
      })`;
      const centre = () => evaluate(`(() => {
        const box = document.querySelector('#stage').getBoundingClientRect();
        return [Math.round(box.left + box.width / 2), Math.round(box.top + box.height / 2)];
      })()`);
      const read = [];
      for (const skin of SKINS) {
        await open(1, skin);
        await set({ ...BASE });
        await refit();
        await settled();
        const one = {
          skin,
          filters: await evaluate("['#stage #sketch', '#stage #glow'].map((selector) => document.querySelector(selector)?.tagName ?? null)"),
          rest: [await evaluate(look)], during: {},
        };
        // Every movement is followed by a wait for the picture to be still
        // and another reading at rest: the effect must come back each time.
        const moved = async (name, during) => {
          one.during[name] = during;
          await settled();
          one.rest.push(await evaluate(look));
        };

        await moved('view', await evaluate(`(() => { floorplan.animateView({ theta: 45 }); return ${look}; })()`));
        await moved('build', await evaluate(`(() => { floorplan.build(); return ${look}; })()`));

        // Read in the page, in the frame after the wheel event, so a stalled
        // machine cannot let the zoom settle before the reading is taken.
        await evaluate(`(() => {
          globalThis.__duringWheel = new Promise((resolve) => {
            document.addEventListener('wheel', () => requestAnimationFrame(() => resolve(${look})), { once: true, capture: true });
          });
        })()`);
        await wheel(-120);
        await moved('wheel', await evaluate('globalThis.__duringWheel'));

        const from = await centre();
        const to = [from[0] + 30, from[1] + 15];
        await mouse('mouseMoved', from);
        await mouse('mousePressed', from, { button: 'left', buttons: 1, clickCount: 1 });
        await mouse('mouseMoved', to, { button: 'left', buttons: 1 });
        await frames();
        const panning = await evaluate(look);
        await mouse('mouseReleased', to, { button: 'left', clickCount: 1 });
        await moved('pan', panning);

        await moved('slider', await evaluate(`(() => {
          document.querySelector('#wall-height').dispatchEvent(new Event('input', { bubbles: true }));
          return ${look};
        })()`));

        // The layout editor: a press on the first desk and a move with the
        // button held. The filter is read before the release. The floor is
        // fitted at the first view again beforehand: the turn, the zoom and
        // the pan above may have left that desk under the editor's toolbar,
        // where a press would never reach the stage.
        await set({ ...BASE });
        await refit();
        await evaluate('floorplan.editLayout()');
        await settled();
        const desk = await evaluate(`(() => {
          const item = floorplan.plan.furniture.find((entry) => entry.type === 'desk');
          const point = floorplan.clientPoint(item.x, item.y, item.h ?? 0.75);
          return {
            editing: floorplan.editing, point, picked: floorplan.scene.pick(...point).itemId === item.id,
            reachable: document.elementFromPoint(...point) === document.querySelector('#stage'),
          };
        })()`);
        await mouse('mouseMoved', desk.point);
        await mouse('mousePressed', desk.point, { button: 'left', buttons: 1, clickCount: 1 });
        await mouse('mouseMoved', [desk.point[0] + 30, desk.point[1]], { button: 'left', buttons: 1 });
        await frames();
        const dragging = await evaluate(`({ ...${look}, selected: floorplan.editSelection.length })`);
        await mouse('mouseReleased', [desk.point[0] + 30, desk.point[1]], { button: 'left', clickCount: 1 });
        one.editor = { editing: desk.editing, picked: desk.picked, reachable: desk.reachable, selected: dragging.selected };
        one.during.editor = { filter: dragging.filter, moving: dragging.moving };
        // Closing the editor loads the floor again, after the catalogue has
        // been read once more; the reading at rest is of that new picture.
        one.closed = await evaluate(`(async () => {
          const frame = () => new Promise((resolve) => requestAnimationFrame(resolve));
          document.querySelector('#edit-discard').click();
          const began = performance.now();
          while (floorplan.state.build >= 1) {
            if (performance.now() - began > 10000) throw new Error('the floor did not reload within 10 s of discarding the layout edit');
            await frame();
          }
          while (floorplan.state.build < 1 || floorplan.state.moving) {
            if (performance.now() - began > 30000) throw new Error('the floor was not built again within 30 s');
            await frame();
          }
          return !floorplan.editing;
        })()`);
        await settled();
        one.rest.push(await evaluate(look));
        one.filtersAfter = await evaluate("['#stage #sketch', '#stage #glow'].map((selector) => document.querySelector(selector)?.tagName ?? null)");
        await mouse('mouseMoved', [2, 2]);
        read.push(one);
      }
      notes['effects-at-rest'] = read.map(({ skin, rest, during, editor }) => ({ skin, rest, during, editor }));
      const KINDS = ['view', 'build', 'wheel', 'pan', 'slider', 'editor'];
      return read.length === SKINS.length && read.every((one) => {
        const want = EFFECTS[one.skin] ?? 'none';
        return one.filters.join() === 'filter,filter' && one.filtersAfter.join() === 'filter,filter'
          && one.rest.length === KINDS.length + 1 && one.rest.every((at) => at.filter === want && at.moving === false)
          && Object.keys(one.during).join() === KINDS.join()
          && KINDS.every((kind) => one.during[kind].filter === 'none' && one.during[kind].moving === true)
          && one.editor.editing === true && one.editor.picked === true && one.editor.reachable === true
          && one.editor.selected === 1 && one.closed === true;
      });
    }],
    // Where the hatching falls, read with the picture replaced by it: on the
    // hatched skin some of what the blocks cover and not all of it; from
    // directly above, where only tops show, nothing; and on a skin that
    // does not hatch, nothing. The blocks' own coverage is read beside each,
    // so a nothing is never the nothing of an empty picture.
    ['hatch', async () => {
      const covered = (values) => set({ ...BASE, ...values }).then(() => evaluate(`(() => {
        const debug = floorplan.scene.debug;
        try {
          debug.only = 'hatch';
          const hatch = debug.coverage();
          debug.only = 'blocks';
          return { hatch, blocks: debug.coverage(), ratio: devicePixelRatio, skinHatches: debug.palette.hatch };
        } finally { debug.only = null; }
      })()`));
      await open(1, 'sketch');
      const read = { sketch: await covered(PRESETS.iso), above: await covered(PRESETS.plan) };
      read.onlyAfter = await evaluate('floorplan.scene.debug.only');
      await open(1, 'model');
      read.model = await covered(PRESETS.iso);
      read.onlyAfter ??= await evaluate('floorplan.scene.debug.only');
      notes.hatch = read;
      const { sketch, above, model } = read;
      return read.onlyAfter === null && sketch.skinHatches === true && model.skinHatches === false
        && sketch.hatch > 0 && sketch.hatch < sketch.blocks
        && above.hatch === 0 && above.blocks > 0
        && model.hatch === 0 && model.blocks > 0;
    }],
    // A hover changes the canvas (the room under the pointer is tinted), and
    // a filtered canvas is filtered again each time it changes. The pointer
    // is real input, moved as the interaction trial's hover moves it, on a
    // dense display, where the canvas has four times the pixels to filter.
    // The intervals are between animation frames in the page; the hover must
    // have redrawn the canvas, and the filter must have been on throughout,
    // or the frames would prove nothing.
    ['hover-effects', async () => {
      const read = [];
      for (const skin of Object.keys(EFFECTS)) {
        await open(2, skin);
        await set({ ...BASE });
        await refit();
        await settled();
        const box = await evaluate("(({ left, top, width, height }) => ({ left, top, width, height }))(document.querySelector('#stage').getBoundingClientRect())");
        await mouse('mouseMoved', [box.left + box.width * 0.1, box.top + box.height * HOVER_ROWS[0]]);
        await frames();
        await evaluate(`(() => {
          const record = globalThis.__hover = { intervals: [], running: true, draws: floorplan.scene.debug.counters.draws, unfiltered: 0 };
          const canvas = document.querySelector('.stage-gl');
          let last = null;
          const tick = (now) => {
            if (!record.running) return;
            if (last !== null) record.intervals.push(now - last);
            last = now;
            if (getComputedStyle(canvas).filter === 'none') record.unfiltered++;
            requestAnimationFrame(tick);
          };
          requestAnimationFrame(tick);
        })()`);
        const span = box.width * 0.8;
        for (const row of HOVER_ROWS) {
          const y = box.top + box.height * row;
          const began = performance.now();
          for (let t = 0; t < HOVER_MS; t = performance.now() - began) {
            // Back and forth, so the pointer never jumps across the stage.
            const travelled = (HOVER_SPEED * t) / 1000;
            const along = travelled % span;
            const x = box.left + box.width * 0.1 + (Math.floor(travelled / span) % 2 ? span - along : along);
            await mouse('mouseMoved', [x, y]);
            await new Promise((resolve) => setTimeout(resolve, 8));
          }
        }
        const got = await evaluate(`(() => {
          const record = globalThis.__hover;
          record.running = false;
          const sorted = [...record.intervals].sort((a, b) => a - b);
          return {
            ratio: devicePixelRatio, frames: sorted.length, longestMs: sorted.at(-1), p95Ms: sorted[Math.floor(sorted.length * 0.95)],
            draws: floorplan.scene.debug.counters.draws - record.draws, unfiltered: record.unfiltered,
            filter: getComputedStyle(document.querySelector('.stage-gl')).filter,
          };
        })()`);
        await mouse('mouseMoved', [2, 2]);
        if (got.ratio !== 2) throw new Error(`the device pixel ratio is ${got.ratio}, not 2`);
        read.push({ skin, ...got, longestMs: Math.round(got.longestMs * 10) / 10, p95Ms: Math.round(got.p95Ms * 10) / 10 });
      }
      notes['hover-effects'] = read;
      return read.length === 2 && read.every((one) => one.filter === EFFECTS[one.skin] && one.unfiltered === 0
        && one.draws >= HOVER_ROWS.length && one.frames > 0 && one.longestMs <= HOVER_LONGEST_MS);
    }],
    // Refused WebGL2 outright, the page chooses the SVG renderer. Given it
    // for the probe and refused it afterwards, the page tries the WebGL
    // renderer, says so once in the console and draws with SVG instead. Either
    // way the floor is there, drawn once, and nothing of a canvas is.
    ['fallback', async () => {
      const warnings = [];
      const stop = page.on('Runtime.consoleAPICalled', ({ type }) => { if (type === 'warning') warnings.push(type); });
      const read = [];
      try {
        for (const [name, source] of REFUSALS) {
          const { identifier } = await page.call('Page.addScriptToEvaluateOnNewDocument', { source });
          try {
            warnings.length = 0;
            const errors = page.errors.length;
            await open(1, 'model', 'svg', false);
            await frames();
            const got = await evaluate(`({
              renderer: floorplan.renderer, marked: document.querySelector('.stage-wrap').dataset.renderer,
              solids: document.querySelectorAll('#stage .solids path').length,
              canvases: document.querySelectorAll('.stage-gl').length,
              viewports: document.querySelectorAll('#stage g.viewport').length,
              defs: document.querySelectorAll('#stage defs').length,
              targets: document.querySelectorAll('#stage .targets').length,
              asked: globalThis.webgl2Requests.asked, given: globalThis.webgl2Requests.given,
            })`);
            read.push({ name, ...got, warnings: warnings.length, errors: page.errors.length - errors });
          } finally {
            // The checks after this one, and a run that fails here, must
            // meet the browser as it is.
            await page.call('Page.removeScriptToEvaluateOnNewDocument', { identifier });
          }
        }
      } finally { stop(); }
      notes.fallback = read;
      const [none, late] = read;
      return read.length === 2
        && read.every((one) => one.renderer === 'svg' && one.marked === 'svg' && one.solids > 0 && one.canvases === 0
          && one.viewports === 1 && one.defs === 1 && one.targets === 0 && one.errors === 0)
        // The probe was refused, so the WebGL renderer was never tried.
        && none.asked === 1 && none.given === 0 && none.warnings === 0
        // The probe passed and the renderer's own request was refused.
        && late.asked === 2 && late.given === 1 && late.warnings === 1;
    }],
  ];

  if (shots) {
    // The page as a visitor finds it: its own first view, the build run to
    // its end, the pointer off the floor, the fonts in.
    await mkdir(shots, { recursive: true });
    const saved = [];
    for (const skin of SKINS) {
      for (const renderer of ['svg', 'webgl']) {
        await open(1, skin, renderer);
        await mouse('mouseMoved', [2, 2]);
        const at = await evaluate(`(async () => {
          await document.fonts.ready;
          await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
          const { theta, phi, build, moving } = floorplan.state;
          return {
            theta, phi, build, moving, ratio: devicePixelRatio, size: [innerWidth, innerHeight],
            skin: document.querySelector('.stage-wrap').dataset.skin, held: document.querySelector('.stage-wrap').classList.contains('moving'),
          };
        })()`);
        const [width, height] = VIEWPORT;
        if (at.theta !== PRESETS.iso.theta || at.phi !== PRESETS.iso.phi || at.build !== 1 || at.moving || at.held
          || at.ratio !== 1 || at.size[0] !== width || at.size[1] !== height || at.skin !== skin) {
          throw new Error(`the ${skin} page is not at rest at the first view: ${JSON.stringify(at)}`);
        }
        const { data } = await page.call('Page.captureScreenshot', { format: 'png' });
        const name = `${skin}-${renderer}.png`;
        await writeFile(join(shots, name), Buffer.from(data, 'base64'));
        saved.push(name);
      }
    }
    await mkdir(dirname(output), { recursive: true });
    await writeFile(output, `${JSON.stringify({ schema: 1, plan: PLAN, viewport: VIEWPORT, ratio: 1, screenshots: saved }, null, 2)}\n`);
    if (page.errors.length) {
      for (const error of page.errors) console.log(error);
      process.exitCode = 1;
    } else console.log(`SAVED: ${saved.length} screenshots in ${shots}`);
  } else {
    const results = {};
    for (const [name, check] of checks) {
      try {
        results[name] = (await check()) === true;
      } catch (err) {
        // A check that could not run has not passed; the rest still run.
        results[name] = false;
        console.error(`${name}: ${err.message}`);
      }
    }

    await mkdir(dirname(output), { recursive: true });
    await writeFile(output, `${JSON.stringify({ schema: 1, plan: PLAN, renderer: 'webgl', checks: results, notes }, null, 2)}\n`);

    const failed = Object.keys(results).filter((name) => !results[name]);
    if (!failed.length && !page.errors.length) {
      console.log(`PASS: ${checks.length} checks`);
    } else {
      console.log(`FAIL: ${failed.join(', ')}`);
      for (const error of page.errors) console.log(error);
      process.exitCode = 1;
    }
  }
} catch (err) {
  console.error(err.message);
  for (const error of page?.errors ?? []) console.error(error);
  process.exitCode = 1;
} finally {
  if (targetId) await browser.call('Target.closeTarget', { targetId });
  page?.close();
  browser.close();
}
