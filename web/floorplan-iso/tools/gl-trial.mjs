#!/usr/bin/env node
// Checks, in a real Chrome, what only a graphics card can show of the WebGL
// renderer: that the canvas is the stage's size, that the picture answers to
// the page's state, and that it survives a lost context. Which calls a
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
  const open = async (ratio) => {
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
    url.searchParams.set('skin', 'model');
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
