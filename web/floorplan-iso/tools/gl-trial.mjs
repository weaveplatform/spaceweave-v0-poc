#!/usr/bin/env node
// Checks, in a real Chrome, what only a graphics card can show of the WebGL
// renderer: that the canvas is the stage's size, that the picture answers to
// the page's state, that it survives a lost context, that the outlines keep
// their width and show over their own faces, that every skin's colours reach
// the pixels, and that glazing is drawn and can be switched off. Which calls
// a change costs is proven without a browser, in test/gl-renderer.test.js;
// frame rates are the interaction trial's job.
//
// Attach to an isolated Chrome debugging port; open and close only our own tab.
// The output holds check names, booleans and counts of pixels, never
// coordinates.
import { mkdir, writeFile } from 'node:fs/promises';
import { dirname } from 'node:path';
import { connect } from './browser.mjs';

const USAGE = 'usage: gl-trial.mjs <site-url> <output.json>';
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
  // string is kept.
  const open = async (ratio, skin = 'model') => {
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
    url.searchParams.set('renderer', 'webgl');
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
    if (renderer !== 'webgl') throw new Error(`the page chose the ${renderer} renderer: this Chrome has no WebGL2`);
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
  ];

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
} catch (err) {
  console.error(err.message);
  for (const error of page?.errors ?? []) console.error(error);
  process.exitCode = 1;
} finally {
  if (targetId) await browser.call('Target.closeTarget', { targetId });
  page?.close();
  browser.close();
}
