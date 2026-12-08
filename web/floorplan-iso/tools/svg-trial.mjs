#!/usr/bin/env node
// Checks, in a real Chrome, what the SVG renderer's gesture fixes change in
// the page: what is rewritten while the camera moves and what is left once it
// has settled. Frame rates are the interaction trial's job, not this one's.
//
// Attach to an isolated Chrome debugging port; open and close only our own tab.
// The output holds check names, booleans and short notes, never coordinates.
import { mkdir, writeFile } from 'node:fs/promises';
import { dirname } from 'node:path';
import { connect } from './browser.mjs';

const USAGE = 'usage: svg-trial.mjs <site-url> <output.json>';
// A built-in plan, so the static site is enough: no product API is needed.
const PLAN = 'clinic';
const VIEWPORT = [1440, 900];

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
  // Real input, so d3-zoom's own listeners and the browser's hit testing run.
  const mouse = (type, point, extra = {}) => page.call('Input.dispatchMouseEvent', { type, ...point, ...extra });
  const twoFrames = () => evaluate('new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))');

  // One read of the condition is not enough: when the layout editor closes,
  // the page reloads the floor a little later, after it has re-read the
  // catalogue, and until that reload begins the condition already holds.
  const settled = () => evaluate(`new Promise((resolve, reject) => {
    const began = performance.now();
    let since = null;
    const check = (now) => {
      if (floorplan.state.build >= 1 && !floorplan.state.moving) {
        since ??= now;
        if (now - since >= 500) return resolve(true);
      } else since = null;
      if (performance.now() - began > 20000) return reject(new Error('the floor did not settle within 20 s'));
      requestAnimationFrame(check);
    };
    requestAnimationFrame(check);
  })`);

  // Every check that opens the layout editor ends with this. Waiting to see
  // the build restart is what tells the reload has begun.
  const leaveEditor = async () => {
    await evaluate(`new Promise((resolve, reject) => {
      document.querySelector('#edit-discard').click();
      const began = performance.now();
      let closed = false;
      const check = () => {
        closed ||= !floorplan.editing;
        if (closed && floorplan.state.build < 1) return resolve(true);
        if (performance.now() - began > 10000) {
          return reject(new Error(closed ? 'the floor did not reload within 10 s of leaving the layout editor' : 'the layout editor did not close'));
        }
        requestAnimationFrame(check);
      };
      check();
    })`);
    await settled();
  };

  await page.call('Page.enable');
  await page.call('Runtime.enable');
  const [width, height] = VIEWPORT;
  await page.call('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false });

  // The site's own query string is kept. renderer=svg keeps this trial on the
  // SVG renderer once the page offers another.
  const url = new URL(site);
  url.searchParams.set('plan', PLAN);
  url.searchParams.set('skin', 'model');
  url.searchParams.set('renderer', 'svg');
  await page.call('Page.navigate', { url: url.href });
  let ready = false;
  for (let i = 0; i < 300 && !ready; i++) {
    ready = await evaluate('Boolean(globalThis.floorplan) && Boolean(floorplan.plan) && floorplan.state.build >= 1 && !floorplan.state.moving');
    if (!ready) await new Promise((resolve) => setTimeout(resolve, 100));
  }
  if (!ready) throw new Error(`the floor did not load at ${url.href}`);

  // What a check reads of the page, in one round trip so the parts belong to
  // the same moment.
  const READ = `(() => {
    const stage = document.querySelector('#stage');
    const m = new DOMMatrix(getComputedStyle(stage).transform);
    return {
      layer: stage.classList.contains('moving-layer'),
      styled: stage.hasAttribute('style'),
      attribute: document.querySelector('.viewport').getAttribute('transform'),
      matrix: [m.a, m.e, m.f],
    };
  })()`;
  const read = () => evaluate(READ);
  // The attribute is d3's "translate(x,y) scale(k)".
  const parts = (attribute) => (attribute.match(/-?\d+(?:\.\d+)?(?:e[-+]?\d+)?/g) ?? []).map(Number);
  const near = (a, b) => Math.abs(a - b) <= 0.01;

  const c = await evaluate(`(() => { const b = document.querySelector('#stage').getBoundingClientRect(); return { x: b.left + b.width / 2, y: b.top + b.height / 2 }; })()`);
  const dragged = { x: c.x + 30, y: c.y + 15 };
  // The drag is held across two checks: the first presses and moves, the
  // second releases.
  let beforeDrag = null;

  // Both the state and the class, in one round trip.
  const MOVING = `({ state: floorplan.state.moving, cls: document.querySelector('.stage-wrap').classList.contains('moving') })`;
  const isMoving = async () => { const m = await evaluate(MOVING); return m.state && m.cls; };
  const isStill = async () => { const m = await evaluate(MOVING); return !m.state && !m.cls; };

  const checks = [
    ['click-is-not-a-gesture', async () => {
      await mouse('mousePressed', c, { button: 'left', buttons: 1, clickCount: 1 });
      await mouse('mouseReleased', c, { button: 'left', clickCount: 1 });
      const after = await read();
      await twoFrames();
      const later = await read();
      return !after.layer && !later.layer;
    }],
    ['drag-moves-the-layer', async () => {
      const before = await read();
      await mouse('mousePressed', c, { button: 'left', buttons: 1, clickCount: 1 });
      await mouse('mouseMoved', dragged, { button: 'left', buttons: 1 });
      await twoFrames();
      const during = await read();
      beforeDrag = before.attribute;
      const [a, e, f] = during.matrix;
      return during.attribute === before.attribute && during.layer && near(a, 1) && near(e, 30) && near(f, 15);
    }],
    ['drag-settles-on-release', async () => {
      await mouse('mouseReleased', dragged, { button: 'left', clickCount: 1 });
      await twoFrames();
      const after = await read();
      if (beforeDrag === null) return false;
      const [x0, y0, k0] = parts(beforeDrag);
      const [x1, y1, k1] = parts(after.attribute);
      return !after.layer && !after.styled && near(x1 - x0, 30) && near(y1 - y0, 15) && k1 === k0;
    }],
    ['wheel-waits-to-settle', async () => {
      const before = await read();
      await mouse('mouseWheel', c, { deltaX: 0, deltaY: -240 });
      // Nothing may be awaited between the wheel and this read: the settle is
      // a fraction of a second away.
      const during = await read();
      await new Promise((resolve) => setTimeout(resolve, 500));
      const after = await read();
      return during.layer && during.attribute === before.attribute
        && !after.layer && !after.styled && parts(after.attribute)[2] > parts(before.attribute)[2];
    }],
    ['slider-motion', async () => {
      const original = await evaluate(`document.querySelector('#wall-height').value`);
      const other = await evaluate(`(() => {
        const input = document.querySelector('#wall-height');
        const step = +input.step;
        return String(+input.value + step <= +input.max ? +input.value + step : +input.value - step);
      })()`);
      const set = (value) => evaluate(`(() => {
        const input = document.querySelector('#wall-height');
        input.value = ${JSON.stringify(value)};
        input.dispatchEvent(new Event('input', { bubbles: true }));
      })()`);
      await set(other);
      const during = await isMoving();
      await set(original);
      await evaluate('new Promise((r) => { let n = 0; const f = () => (++n >= 30 ? r() : requestAnimationFrame(f)); f(); })');
      return during && await isStill();
    }],
    ['fit-motion', async () => {
      await evaluate(`document.querySelector('#reset').click()`);
      await twoFrames();
      const during = await isMoving();
      await new Promise((resolve) => setTimeout(resolve, 800));
      return during && await isStill();
    }],
    ['gesture-motion', async () => {
      await mouse('mouseWheel', c, { deltaX: 0, deltaY: -240 });
      await twoFrames();
      const during = await isMoving();
      await new Promise((resolve) => setTimeout(resolve, 500));
      return during && await isStill();
    }],
    ['hover-skipped-during-gesture', async () => {
      const box = await evaluate(`(() => { const b = document.querySelector('#stage').getBoundingClientRect(); return { left: b.left, width: b.width, y: b.top + b.height / 2 }; })()`);
      const points = [0, 1, 2, 3, 4, 5].map((i) => ({ x: box.left + box.width * (0.2 + 0.12 * i), y: box.y }));
      await evaluate(`(() => {
        globalThis.__hoverRecords = 0;
        globalThis.__hoverObserver?.disconnect();
        globalThis.__hoverObserver = new MutationObserver((records) => { globalThis.__hoverRecords += records.length; });
        for (const selector of ['.hover-fill', '.overlay', '.solids']) {
          globalThis.__hoverObserver.observe(document.querySelector(selector), { attributes: true, childList: true, subtree: true });
        }
      })()`);
      const flush = () => evaluate('globalThis.__hoverRecords += globalThis.__hoverObserver.takeRecords().length');
      for (const p of points) { await mouse('mouseMoved', p); await twoFrames(); }
      await flush();
      const atRest = await evaluate('globalThis.__hoverRecords');
      await mouse('mouseMoved', { x: 5, y: 5 });
      await twoFrames();
      await flush();
      await evaluate('globalThis.__hoverRecords = 0');
      for (let i = 0; i < points.length; i++) {
        await mouse('mouseWheel', points[i], { deltaX: 0, deltaY: i % 2 ? 40 : -40 });
        await mouse('mouseMoved', points[i]);
      }
      const during = await evaluate(`(() => {
        globalThis.__hoverRecords += globalThis.__hoverObserver.takeRecords().length;
        return {
          gesturing: document.querySelector('#stage').classList.contains('gesturing'),
          hidden: document.querySelector('#tooltip').hidden,
          records: globalThis.__hoverRecords,
        };
      })()`);
      await evaluate('globalThis.__hoverObserver.disconnect()');
      if (!during.gesturing) notes['hover-skipped-during-gesture'] = 'the sweep outran the gesture: #stage no longer had the class gesturing';
      if (atRest === 0) notes['hover-skipped-during-gesture'] = 'hovering at rest changed nothing, so the check proves nothing';
      return atRest > 0 && during.gesturing && during.hidden && during.records === 0;
    }],
    ['hover-resumes-after-gesture', async () => {
      await new Promise((resolve) => setTimeout(resolve, 500));
      const p = await evaluate(`(() => {
        for (const path of document.querySelectorAll('.floors path')) {
          const b = path.getBoundingClientRect();
          for (let i = 1; i < 8; i++) for (let j = 1; j < 8; j++) {
            const x = b.left + b.width * i / 8, y = b.top + b.height * j / 8;
            if (document.elementFromPoint(x, y) === path) return { x, y };
          }
        }
        return null;
      })()`);
      if (!p) return false;
      const hidden = () => evaluate(`document.querySelector('#tooltip').hidden`);
      await mouse('mouseMoved', p);
      await twoFrames();
      const shown = !await hidden();
      await mouse('mouseWheel', p, { deltaX: 0, deltaY: -40 });
      await new Promise((resolve) => setTimeout(resolve, 500));
      const quiet = await hidden() && await evaluate(`!document.querySelector('#stage').classList.contains('gesturing')`);
      await mouse('mouseMoved', { x: p.x + 1, y: p.y });
      await twoFrames();
      const resumed = !await hidden() && await evaluate(`document.querySelectorAll('.hover-fill path').length === 1`);
      await mouse('mouseMoved', { x: 5, y: 5 });
      return shown && quiet && resumed;
    }],
    // Last: it leaves through the editor's discard, which reloads the floor.
    ['editor-drag-motion', async () => {
      await evaluate('floorplan.editLayout()');
      await evaluate(`new Promise((resolve, reject) => {
        const began = performance.now();
        const check = () => {
          if (floorplan.editing && !document.querySelector('#edit-bar').hidden) return resolve(true);
          if (performance.now() - began > 10000) return reject(new Error('the layout editor did not open'));
          requestAnimationFrame(check);
        };
        check();
      })`);
      const at = await evaluate(`(() => {
        for (const path of document.querySelectorAll('#stage [data-item-id]')) {
          const b = path.getBoundingClientRect();
          const x = b.left + b.width / 2, y = b.top + b.height / 2;
          if (document.elementFromPoint(x, y) === path) return { x, y };
        }
        return null;
      })()`);
      if (!at) return false;
      await mouse('mousePressed', at, { button: 'left', buttons: 1, clickCount: 1 });
      await mouse('mouseMoved', { x: at.x + 40, y: at.y }, { button: 'left', buttons: 1 });
      await twoFrames();
      const during = await isMoving();
      await mouse('mouseReleased', { x: at.x + 40, y: at.y }, { button: 'left', clickCount: 1 });
      await twoFrames();
      const after = await isStill();
      await leaveEditor();
      return during && after;
    }],
  ];

  const results = {};
  const notes = {};
  for (const [name, check] of checks) {
    try {
      // drag-settles-on-release starts with the mouse still held from the
      // check before it. The picture counts as moving for the whole drag, so
      // waiting for it to settle here would wait for a release that only the
      // check itself performs.
      if (name !== 'drag-settles-on-release') await settled();
      results[name] = (await check()) === true;
    } catch (err) {
      // A check that could not run has not passed; the rest still run.
      results[name] = false;
      console.error(`${name}: ${err.message}`);
    }
  }

  await mkdir(dirname(output), { recursive: true });
  await writeFile(output, `${JSON.stringify({ schema: 1, plan: PLAN, checks: results, notes }, null, 2)}\n`);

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
