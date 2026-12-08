#!/usr/bin/env node
// Checks, in a real Chrome, what only a graphics card can show of the WebGL
// renderer: that the canvas is the stage's size, that the picture answers to
// the page's state, that it survives a lost context, and that the outlines
// keep their width and show over their own faces. Which calls a
// change costs is proven without a browser, in test/gl-renderer.test.js;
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
