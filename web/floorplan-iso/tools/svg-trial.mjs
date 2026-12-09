#!/usr/bin/env node
// Checks, in a real Chrome, what the SVG renderer's gesture fixes change in
// the page: what is rewritten while the camera moves and what is left once it
// has settled. Frame rates are the interaction trial's job, not this one's.
//
// Attach to an isolated Chrome debugging port; open and close only our own tab.
// The output holds check names, booleans and short notes, never coordinates.
//
// --fingerprint <file> proves a change left the picture alone. Run against the
// site as it was, it records a hash of everything drawn on the large floor in
// six states; run against the changed site with the same file, it adds the
// check svg-fingerprint, which passes when all six hashes are the same.
//
// The page draws with WebGL where it can, so this trial has to be given the
// SVG renderer one of the two ways a visitor gets it: a site URL ending
// ?renderer=svg, or SPACEWEAVE_NO_WEBGL2=1, which runs the page as a browser
// without WebGL2 would and so proves the fallback. It stops if the page
// chose otherwise.
import { createHash } from 'node:crypto';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { dirname } from 'node:path';
import { PRESETS } from '../js/projection.js';
import { connect } from './browser.mjs';

const USAGE = 'usage: svg-trial.mjs <site-url> <output.json> [--fingerprint <file>]';
// A built-in plan, so the static site is enough: no product API is needed.
const PLAN = 'clinic';
const VIEWPORT = [1440, 900];

// The plan the fingerprint is taken on: the checks above it only need a floor,
// the fingerprint needs every kind of block the renderer draws.
const FINGERPRINT_PLAN = 'large-floor';
// Everything the page's controls can change, so a state means the same
// picture whatever an earlier check left behind. Each view is taken whole,
// and half built with the cutaway on, which is where blocks are cut, hidden
// and grown.
const FINGERPRINT_BASE = {
  wallHeight: 1.5, cutawayMode: 'exterior', cutHeight: 0.3, activeRoom: null,
  furniture: true, doors: true, glass: true, labels: true, people: true, moving: false,
};
const FINGERPRINT_STATES = ['iso', 'bird', 'plan'].flatMap((view) => [
  [`${view}-built`, { ...FINGERPRINT_BASE, ...PRESETS[view], build: 1, cutaway: false }],
  [`${view}-half-built-cutaway`, { ...FINGERPRINT_BASE, ...PRESETS[view], build: 0.5, cutaway: true }],
]);

const argv = process.argv.slice(2);
let fingerprintFile = null;
const flag = argv.indexOf('--fingerprint');
if (flag !== -1) {
  [, fingerprintFile = null] = argv.splice(flag, 2);
  if (!fingerprintFile) argv.length = 0;
}
if (argv.length !== 2) {
  console.error(USAGE);
  process.exit(2);
}
const [site, output] = argv;

// Run the page as in a browser that has no WebGL2.
const webgl2Disabled = process.env.SPACEWEAVE_NO_WEBGL2 === '1';
const NO_WEBGL2 = `(() => {
  const real = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function getContext(type, ...rest) {
    return type === 'webgl2' ? null : real.call(this, type, ...rest);
  };
})()`;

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

  // Before any page of ours exists, so the page's own probe meets it.
  if (webgl2Disabled) await page.call('Page.addScriptToEvaluateOnNewDocument', { source: NO_WEBGL2 });

  // The site's own query string is kept, renderer and all: the trial does not
  // choose the renderer, it checks which one the page chose.
  let renderer = null;
  const open = async (plan) => {
    const url = new URL(site);
    url.searchParams.set('plan', plan);
    url.searchParams.set('skin', 'model');
    await page.call('Page.navigate', { url: url.href });
    let ready = false;
    for (let i = 0; i < 300 && !ready; i++) {
      // The page being left answers until the navigation commits, so the
      // plan is checked as well.
      ready = await evaluate(`Boolean(globalThis.floorplan) && Boolean(floorplan.plan)
        && new URLSearchParams(location.search).get('plan') === ${JSON.stringify(plan)}
        && floorplan.state.build >= 1 && !floorplan.state.moving`).catch(() => false);
      if (!ready) await new Promise((resolve) => setTimeout(resolve, 100));
    }
    if (!ready) throw new Error(`the floor did not load at ${url.href}`);
    // Every check below reads SVG elements the other renderer never makes.
    renderer = await evaluate('floorplan.renderer');
    if (renderer !== 'svg') throw new Error('svg-trial needs the SVG renderer; add ?renderer=svg');
  };
  await open(PLAN);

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

  const SKINS = ['model', 'clay', 'blueprint', 'sketch', 'neon', 'pastel'];
  const setSkin = async (id) => {
    await evaluate(`document.querySelector('#skins input[value="${id}"]').click()`);
    await twoFrames();
  };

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
    ['stroke-follows-zoom', async () => {
      // No desk may be hovered or selected: those rules set their own widths.
      await page.call('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
      await page.call('Input.dispatchKeyEvent', { type: 'keyUp', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
      await mouse('mouseMoved', { x: 5, y: 5 });
      await twoFrames();
      // Every width is read as screen pixels: the computed width times k.
      const measure = () => evaluate(`(() => {
        const k = d3.zoomTransform(document.querySelector('#stage')).k;
        const edge = parseFloat(getComputedStyle(document.querySelector('.stage-wrap')).getPropertyValue('--edge-width'));
        const width = (node) => parseFloat(getComputedStyle(node).strokeWidth) * k;
        const solid = [...document.querySelectorAll('.solids path')]
          .find((p) => !p.hasAttribute('data-desk-id') && !p.classList.contains('hatch') && !p.classList.contains('glass'));
        const base = document.querySelector('.base path');
        const floor = [...document.querySelectorAll('.floors path')].find((p) => !p.classList.contains('zone'));
        const zone = document.querySelector('.floors path.zone');
        return {
          k, edge,
          solid: solid && width(solid), base: base && width(base), floor: floor && width(floor),
          zone: zone && {
            width: width(zone),
            dashes: getComputedStyle(zone).strokeDasharray.split(/[ ,]+/).map((d) => parseFloat(d) * k),
          },
        };
      })()`);
      const right = (m) => m.solid !== null && m.base !== null && m.floor !== null
        && near(m.solid, m.edge) && near(m.base, 0.6) && near(m.floor, 0.6)
        && (m.zone === null || (near(m.zone.width, 1.2) && m.zone.dashes.length === 2
          && near(m.zone.dashes[0], 5) && near(m.zone.dashes[1], 4)));
      const first = await measure();
      if (first.zone === null) notes['stroke-follows-zoom'] = 'the plan has no zone, so zone widths and dashes were not checked';
      await mouse('mouseWheel', c, { deltaX: 0, deltaY: -240 });
      await new Promise((resolve) => setTimeout(resolve, 500));
      const second = await measure();
      return right(first) && right(second) && !near(first.k, second.k);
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
    ['shadow-at-rest', async () => {
      let ok = true;
      for (const skin of SKINS) {
        await setSkin(skin);
        ok &&= await evaluate(`(() => {
          const shadow = document.querySelector('.shadow');
          const opacity = parseFloat(getComputedStyle(document.querySelector('.stage-wrap')).getPropertyValue('--shadow-opacity'));
          const shown = (el) => getComputedStyle(el).display !== 'none';
          const unfiltered = [...shadow.querySelectorAll('*')].every((el) => getComputedStyle(el).filter === 'none');
          if (opacity === 0) return !shown(shadow) && unfiltered;
          const image = shadow.querySelector('image'), path = shadow.querySelector('path');
          return Boolean(image) && (image.getAttribute('href') ?? '').startsWith('data:image/png') && !shown(path) && unfiltered;
        })()`);
      }
      await setSkin('model');
      return ok;
    }],
    ['shadow-while-moving', async () => {
      await setSkin('clay');
      const shown = `(() => {
        const on = (selector) => { const el = document.querySelector(selector); return Boolean(el) && getComputedStyle(el).display !== 'none'; };
        return { path: on('.shadow path'), image: on('.shadow image') };
      })()`;
      const setMoving = async (moving) => {
        await evaluate(`(() => { floorplan.state.moving = ${moving}; floorplan.invalidate(); })()`);
        await twoFrames();
        return evaluate(shown);
      };
      const during = await setMoving(true);
      const after = await setMoving(false);
      await setSkin('model');
      return during.path && !during.image && !after.path && after.image;
    }],
    ['tile-grid-is-patterns', async () => {
      let ok = true;
      for (const skin of SKINS) {
        await setSkin(skin);
        ok &&= await evaluate(`(() => {
          const one = [...document.querySelectorAll('.tiles path')].every((path) => (path.getAttribute('d') ?? '').split('M').length === 2);
          const filled = [...document.querySelectorAll('.tiles .grid path')].some((path) => (path.getAttribute('fill') ?? '').startsWith('url(#tile-'));
          return one && filled;
        })()`);
      }
      await setSkin('model');
      return ok;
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
    // It leaves through the editor's discard, which reloads the floor.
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
    // The four checks below share one open layout editor. The first opens it;
    // leaveEditor closes it at the end of the last.
    ['select-all-is-drawn', async () => {
      await settled();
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
      await evaluate("document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', metaKey: true, ctrlKey: true, bubbles: true }))");
      await twoFrames();
      return evaluate(`(() => {
        const paths = [...document.querySelectorAll('.solids path[data-item-id]')];
        return document.querySelector('#edit-count').textContent !== 'Nothing selected'
          && paths.length > 0 && paths.every((p) => p.classList.contains('item-selected'))
          && document.querySelectorAll('.edit-overlay path.footprint').length > 0;
      })()`);
    }],
    ['clear-selection-is-drawn', async () => {
      await settled();
      await evaluate("document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))");
      await twoFrames();
      return evaluate(`floorplan.editing && !document.querySelector('.solids path.item-selected')
        && !document.querySelector('.edit-overlay path.footprint')`);
    }],
    ['lasso-is-drawn', async () => {
      await settled();
      const q = await evaluate(`(() => {
        const b = document.querySelector('#stage').getBoundingClientRect();
        for (let fy = 0.2; fy <= 0.8; fy += 0.05) {
          for (let fx = 0.2; fx <= 0.8; fx += 0.05) {
            const x = b.left + b.width * fx; const y = b.top + b.height * fy;
            if (x + 80 > b.right || y + 80 > b.bottom) continue;
            const el = document.elementFromPoint(x, y);
            if (el && !el.closest('[data-item-id]')) return { x, y };
          }
        }
        return null;
      })()`);
      if (!q) return false;
      const lassoD = () => evaluate("document.querySelector('.edit-overlay path.lasso')?.getAttribute('d') ?? null");
      await mouse('mousePressed', q, { button: 'left', buttons: 1, clickCount: 1 });
      await mouse('mouseMoved', { x: q.x + 40, y: q.y + 40 }, { button: 'left', buttons: 1 });
      await twoFrames();
      const first = await lassoD();
      await mouse('mouseMoved', { x: q.x + 80, y: q.y + 80 }, { button: 'left', buttons: 1 });
      await twoFrames();
      const second = await lassoD();
      await mouse('mouseReleased', { x: q.x + 80, y: q.y + 80 }, { button: 'left', clickCount: 1 });
      return first !== null && second !== null && first !== second;
    }],
    ['drag-moves-the-outline', async () => {
      await settled();
      const p = await evaluate(`(() => {
        for (const path of document.querySelectorAll('.solids path[data-item-id]')) {
          const b = path.getBoundingClientRect();
          const x = b.left + b.width / 2; const y = b.top + b.height / 2;
          if (document.elementFromPoint(x, y) === path) return { x, y, id: path.dataset.itemId };
        }
        return null;
      })()`);
      if (!p) return false;
      await mouse('mousePressed', p, { button: 'left', buttons: 1, clickCount: 1 });
      await mouse('mouseReleased', p, { button: 'left', clickCount: 1 });
      await twoFrames();
      const first = await evaluate(`(() => {
        const f = document.querySelector('.edit-overlay path.footprint');
        const paths = [...document.querySelectorAll('.solids path')].filter((x) => x.dataset.itemId === ${JSON.stringify(p.id)});
        return f && paths.length > 0 && paths.every((x) => x.classList.contains('item-selected')) ? f.getAttribute('d') : null;
      })()`);
      if (first === null) return false;
      await mouse('mousePressed', p, { button: 'left', buttons: 1, clickCount: 1 });
      await mouse('mouseMoved', { x: p.x + 40, y: p.y }, { button: 'left', buttons: 1 });
      await twoFrames();
      const moved = await evaluate("document.querySelector('.edit-overlay path.footprint')?.getAttribute('d') ?? null");
      await mouse('mouseReleased', { x: p.x + 40, y: p.y }, { button: 'left', clickCount: 1 });
      await leaveEditor();
      return moved !== null && moved !== first;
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

  // One hash per state of every element the scene draws, in document order.
  // The zoom transform is on the viewport group, which is not one of them, so
  // the hash does not depend on the window or on where the camera is.
  const fingerprint = async () => {
    await open(FINGERPRINT_PLAN);
    await settled();
    // Nothing hovered: a hover adds a class and a path.
    await mouse('mouseMoved', { x: 5, y: 5 });
    const hashes = {};
    for (const [name, state] of FINGERPRINT_STATES) {
      await evaluate(`(() => { Object.assign(floorplan.state, ${JSON.stringify(state)}); floorplan.invalidate(); })()`);
      await twoFrames();
      const drawn = await evaluate(`(() => {
        const rows = [...document.querySelectorAll('#stage path, #stage text, #stage .person line')].map((el) =>
          [el.tagName, el.getAttribute('class'), el.getAttribute('d'), el.getAttribute('fill'), el.getAttribute('transform')]);
        return { solids: document.querySelectorAll('#stage .solids path').length, json: JSON.stringify(rows) };
      })()`);
      // An empty picture would hash the same on any two sites.
      if (!drawn.solids) throw new Error(`nothing was drawn in the state ${name}`);
      hashes[name] = createHash('sha256').update(drawn.json).digest('hex');
    }
    return hashes;
  };
  let recorded = false, counted = checks.length;
  if (fingerprintFile) {
    try {
      const hashes = await fingerprint();
      const before = await readFile(fingerprintFile, 'utf8').then(JSON.parse, (err) => {
        if (err.code === 'ENOENT') return null;
        throw err;
      });
      if (before === null) {
        await mkdir(dirname(fingerprintFile), { recursive: true });
        await writeFile(fingerprintFile, `${JSON.stringify(hashes, null, 2)}\n`);
        recorded = true;
      } else {
        counted += 1;
        const differ = FINGERPRINT_STATES.map(([name]) => name).filter((name) => hashes[name] !== before[name]);
        results['svg-fingerprint'] = differ.length === 0;
        if (differ.length) notes['svg-fingerprint'] = `differs in: ${differ.join(', ')}`;
      }
    } catch (err) {
      // A fingerprint that could not be taken is neither recorded nor passed.
      counted += 1;
      results['svg-fingerprint'] = false;
      console.error(`svg-fingerprint: ${err.message}`);
    }
  }

  await mkdir(dirname(output), { recursive: true });
  await writeFile(output, `${JSON.stringify({ schema: 1, plan: PLAN, renderer, webgl2Disabled, checks: results, notes }, null, 2)}\n`);

  if (recorded) console.log(`RECORDED: ${FINGERPRINT_STATES.length} states`);
  const failed = Object.keys(results).filter((name) => !results[name]);
  if (!failed.length && !page.errors.length) {
    console.log(`PASS: ${counted} checks`);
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
