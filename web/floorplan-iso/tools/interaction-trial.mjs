#!/usr/bin/env node
// Measures every interaction on the large floor in a real Chrome, and says
// whether the budgets named on the command line were met.
//
// Attach to an isolated Chrome debugging port; open and close only our own tab.
// The output holds timings and counts, never plan coordinates.
//
// The trial knows no budget and no renderer: budgets come from the command
// line, and the page is driven through `globalThis.floorplan` and through
// events dispatched on whatever element is under a point.
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { dirname } from 'node:path';
import { connect } from './browser.mjs';
import { SKINS } from '../js/skins.js';
import { ACTIONS, checkBudgets, compare, markdownTable, metricKeys, parseBudget, summarise } from './trial-metrics.mjs';

const USAGE = 'usage: interaction-trial.mjs <site-url> <output.json> [--baseline <file>] [--budget <budget>]… [--skins <id,id,…>] [--actions <name,name,…>] [--scale <n>]';
const PLAN = 'large-floor';
const VIEWPORT = [1440, 900];
// Under this the tab is not being given its frames, and every number it
// produced would measure the throttling rather than the page.
const IDLE_FRAME_MS = 20;

// Exit statuses: 1 is a missed budget; 2 is a run that measured nothing
// it can stand behind.
class Stop extends Error {
  constructor(message, status = 2) { super(message); this.status = status; }
}

function parseArgs(argv) {
  const positional = [];
  const options = { budgets: [], baseline: null, skins: SKINS.map((s) => s.id), actions: ACTIONS.map((a) => a.name), scale: 2 };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (!arg.startsWith('--')) { positional.push(arg); continue; }
    const value = argv[++i];
    if (value === undefined) throw new Stop(`${arg} needs a value\n${USAGE}`);
    if (arg === '--budget') {
      try { options.budgets.push(parseBudget(value)); } catch (err) { throw new Stop(err.message); }
    } else if (arg === '--baseline') options.baseline = value;
    else if (arg === '--skins') {
      options.skins = value.split(',').filter(Boolean);
      const unknown = options.skins.filter((id) => !SKINS.some((s) => s.id === id));
      if (unknown.length || !options.skins.length) throw new Stop(`--skins: unknown skin "${unknown.join(', ')}" (known: ${SKINS.map((s) => s.id).join(', ')})`);
    } else if (arg === '--actions') {
      options.actions = value.split(',').filter(Boolean);
      const unknown = options.actions.filter((name) => !ACTIONS.some((a) => a.name === name));
      if (unknown.length || !options.actions.length) throw new Stop(`--actions: unknown action "${unknown.join(', ')}" (known: ${ACTIONS.map((a) => a.name).join(', ')})`);
    } else if (arg === '--scale') {
      options.scale = Number(value);
      if (!(options.scale > 0)) throw new Stop(`--scale: "${value}" is not a device scale factor`);
    } else throw new Stop(`unknown option ${arg}\n${USAGE}`);
  }
  if (positional.length !== 2) throw new Stop(USAGE);
  [options.site, options.output] = positional;
  return options;
}

// Everything below runs inside the page, so that input and frame timing share
// one clock and one animation-frame loop. A round trip to this process per
// frame would add its own delay to every interval.
function trialKit() {
  const d3 = globalThis.d3;
  const stage = () => document.querySelector('#stage');
  const frame = () => new Promise((resolve) => requestAnimationFrame(resolve));
  const box = () => stage().getBoundingClientRect();
  const centre = () => { const b = box(); return [b.left + b.width / 2, b.top + b.height / 2]; };

  // The element under the point, not a named layer: whichever renderer is
  // active decides what listens there.
  function under(x, y) {
    const el = document.elementFromPoint(x, y);
    if (!el) throw new Error('a trial point fell outside the page');
    return el;
  }
  // d3.zoom reads event.view to find the window it listens on for the rest
  // of a drag; an event without it throws inside d3.
  const common = (x, y) => ({ bubbles: true, cancelable: true, view: window, clientX: x, clientY: y });
  const mouse = (type, x, y) => new MouseEvent(type, { ...common(x, y), button: 0 });
  const wheel = (x, y, deltaY) => new WheelEvent('wheel', { ...common(x, y), deltaY });
  // Pointer 1 is Chrome's mouse. The editor captures the pointer it is given,
  // and capturing one the browser does not know throws.
  const pointer = (type, x, y, bubbles = true) => new PointerEvent(type, {
    ...common(x, y), bubbles, pointerId: 1, pointerType: 'mouse', isPrimary: true, button: 0,
  });
  const key = (init) => document.body.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, cancelable: true, view: window, ...init }));

  // Settled is three things at once. state.moving covers the page's own
  // tweens. The frame interval covers work still draining. The zoom transform
  // covers the Fit glide, which moves the camera without setting state.moving;
  // it is read from d3's record, which is the same whichever renderer draws.
  // minMs is for a glide from the fit to the fit, which never changes the
  // transform and so would look settled at once.
  async function settled(minMs = 0) {
    const began = performance.now();
    const read = () => { const t = d3.zoomTransform(stage()); return [t.k, t.x, t.y]; };
    let last = await frame();
    let was = read();
    for (;;) {
      const now = await frame();
      const is = read();
      const waited = performance.now() - began;
      if (!floorplan.state.moving && now - last < 20 && is.every((v, i) => v === was[i]) && waited >= minMs) return;
      if (waited > 30000) throw new Error('the picture did not settle within 30 s');
      last = now;
      was = is;
    }
  }

  async function built(timeout = 20000) {
    const began = performance.now();
    while (!(floorplan.state.build >= 1 && !floorplan.state.moving)) {
      if (performance.now() - began > timeout) throw new Error(`the build did not settle within ${timeout / 1000} s`);
      await frame();
    }
  }

  // 650 ms is longer than the 600 ms Fit glide.
  async function reset() {
    document.querySelector('#reset').click();
    await settled(650);
  }

  async function chooseSkin(id) {
    document.querySelector(`#skins input[value="${id}"]`).click();
    await settled();
  }

  // One animation-frame loop both issues the input and records the frames it
  // costs. step is called before the next frame is asked for, so a render it
  // schedules runs ahead of this loop in that frame and is over by the time
  // the interval is taken.
  //
  // t is the time since the first input and dt the time since the previous
  // frame. Input is a function of those, never of the frame count: a slow
  // page must travel the same distance as a fast one, or it would be
  // measured doing less work.
  async function measure({ duration = 2000, begin, step, end, until, timeout = 20000 }) {
    const before = floorplan.stats;
    const intervals = [];
    let previous = await frame();
    let now = await frame();
    const t0 = now;
    let dt = now - previous;
    begin?.();
    for (;;) {
      const t = now - t0;
      if (until ? until() : t >= duration) break;
      if (until && t > timeout) throw new Error(`the action did not finish within ${timeout / 1000} s`);
      step?.(t, dt);
      previous = now;
      now = await frame();
      dt = now - previous;
      intervals.push(dt);
    }
    end?.(now - t0, dt);
    // The last input's render is a frame or two behind it.
    await frame();
    await frame();
    const after = floorplan.stats;
    const renders = after.renders - before.renders;
    return { intervals, renderMs: renders ? (after.totalMs - before.totalMs) / renders : null };
  }

  function pan() {
    const [cx, cy] = centre();
    const at = (t) => [cx + 150 * Math.sin((2 * Math.PI * t) / 1000), cy + 80 * Math.sin((2 * Math.PI * t) / 700)];
    return measure({
      begin: () => under(cx, cy).dispatchEvent(mouse('mousedown', cx, cy)),
      step: (t) => window.dispatchEvent(mouse('mousemove', ...at(t))),
      end: (t) => window.dispatchEvent(mouse('mouseup', ...at(t))),
    });
  }

  // d3 scales by 2^(-0.002 × deltaY), so 2.4 a millisecond for a second is
  // 2^4.8, about 28 times, in and then back out. In comes first to stay clear
  // of the lower scale limit. Past the upper limit of 12 a wheel event
  // changes nothing and its frame is free, which would flatter the result;
  // a floor fitted too large for 28 times is zoomed to 11 instead.
  async function zoom() {
    const [cx, cy] = centre();
    const fitted = d3.zoomTransform(stage()).k;
    if (fitted >= 11) throw new Error('the camera is zoomed in too far to measure a zoom');
    const factor = fitted * 2 ** 4.8 < 12 ? 2 ** 4.8 : 11 / fitted;
    const rate = Math.log2(factor) / 0.002 / 1000;
    // The wheel amount is the rate times the time since the previous frame,
    // with the clock stopped at 1,000 ms each way: a frame that straddles
    // the turn or the end is split, so the camera returns to where it began
    // at any frame rate.
    let clock = 0;
    const turn = (dt) => {
      const from = clock;
      clock = Math.min(2000, clock + dt);
      const inMs = Math.max(0, Math.min(clock, 1000) - Math.min(from, 1000));
      const deltaY = rate * (clock - from - 2 * inMs);
      if (deltaY) under(cx, cy).dispatchEvent(wheel(cx, cy, deltaY));
    };
    const result = await measure({ step: (t, dt) => turn(dt), end: (t, dt) => turn(dt) });
    return { ...result, zoomFactor: factor };
  }

  // enter and leave do not bubble and over and out do; a renderer may listen
  // for either pair, so both are sent as a real pointer would send them.
  function hover() {
    const b = box();
    const rows = [0.35, 0.5, 0.65];
    const span = b.width * 0.8;
    let current = null;
    let x = 0;
    let y = 0;
    const leave = () => {
      if (!current) return;
      current.dispatchEvent(pointer('pointerout', x, y));
      current.dispatchEvent(pointer('pointerleave', x, y, false));
      current = null;
    };
    return measure({
      step: (t) => {
        const travelled = (600 * t) / 1000;
        const nx = b.left + b.width * 0.1 + (travelled % span);
        const ny = b.top + b.height * rows[Math.floor(travelled / span) % rows.length];
        const target = under(nx, ny);
        if (target !== current) {
          leave();
          current = target;
          target.dispatchEvent(pointer('pointerover', nx, ny));
          target.dispatchEvent(pointer('pointerenter', nx, ny, false));
        }
        [x, y] = [nx, ny];
        target.dispatchEvent(pointer('pointermove', x, y));
      },
      // Leave nothing hovered for the next action to pay for.
      end: leave,
    });
  }

  // The two below set the state directly rather than through the controls.
  // The slider's step of 0.1 would repeat one height on most frames and hide
  // the cost of a change.
  async function wallSlider() {
    const result = await measure({
      step: (t) => {
        floorplan.state.wallHeight = 0.3 + 2.7 * Math.abs(Math.sin((Math.PI * t) / 1000));
        floorplan.invalidate();
      },
    });
    floorplan.state.wallHeight = 1.5;
    floorplan.invalidate();
    return result;
  }

  async function rotate() {
    const result = await measure({
      step: (t) => {
        floorplan.state.theta = -45 + (90 * t) / 2000;
        floorplan.invalidate();
      },
    });
    floorplan.state.theta = -45;
    floorplan.invalidate();
    return result;
  }

  function build() {
    return measure({
      begin: () => floorplan.build(),
      until: () => floorplan.state.build >= 1 && !floorplan.state.moving,
    });
  }

  // ---- the layout editor
  function stillEditing(after) {
    if (!floorplan.editing) throw new Error(`the layout editor closed during ${after}`);
  }

  // Escape with nothing selected closes the editor, so it is sent only on a
  // selection, and checked rather than repeated.
  function clearSelection() {
    if (floorplan.editSelection.length) key({ key: 'Escape' });
    stillEditing('clearing the selection');
    if (floorplan.editSelection.length) throw new Error('Escape did not clear the selection');
  }

  // Both modifiers: the editor reads one or the other by platform.
  const selectEverything = () => key({ key: 'a', metaKey: true, ctrlKey: true });

  async function openEditor() {
    await floorplan.editLayout();
    if (!floorplan.editing) throw new Error('the layout editor did not open on the large floor');
    await settled();
  }

  // The desk's point stays in the page: it is a place on the plan, and the
  // output holds none.
  let desk = null;
  function pickDesk() {
    const plan = floorplan.plan;
    const b = box();
    const far = (item) => Math.hypot(item.x - plan.WIDTH / 2, item.y - plan.DEPTH / 2);
    const desks = plan.furniture.filter((item) => item.type === 'desk').sort((p, q) => far(p) - far(q)).slice(0, 50);
    for (const item of desks) {
      const point = floorplan.clientPoint(item.x, item.y, item.h ?? 0.75);
      if (!point) continue;
      const [x, y] = point;
      // Away from the edges, so the drag stays on the stage.
      if (x < b.left + b.width * 0.2 || x > b.left + b.width * 0.8 || y < b.top + b.height * 0.2 || y > b.top + b.height * 0.8) continue;
      clearSelection();
      under(x, y).dispatchEvent(pointer('pointerdown', x, y));
      under(x, y).dispatchEvent(pointer('pointerup', x, y));
      // The press selects what is drawn in front, which may be a chair: only
      // a press that selected this desk and nothing else proves the point.
      const picked = floorplan.editSelection;
      if (picked.length === 1 && picked[0] === item.id) { desk = { x, y }; return; }
    }
    throw new Error('no desk among the 50 nearest the middle of the floor was selected by a press on it');
  }

  async function editDrag() {
    pickDesk();
    clearSelection();
    await settled();
    const { x, y } = desk;
    const at = (t) => x + 120 * Math.sin((2 * Math.PI * t) / 1000);
    const result = await measure({
      begin: () => under(x, y).dispatchEvent(pointer('pointerdown', x, y)),
      step: (t) => under(at(t), y).dispatchEvent(pointer('pointermove', at(t), y)),
      end: (t) => under(at(t), y).dispatchEvent(pointer('pointerup', at(t), y)),
    });
    stillEditing('the drag');
    return result;
  }

  async function selectAll() {
    const total = floorplan.plan.furniture.length;
    const times = [];
    for (let i = 0; i < 3; i++) {
      clearSelection();
      await settled();
      const t0 = performance.now();
      selectEverything();
      // The first callback runs in the frame that draws the selection; the
      // second runs once that frame has been presented.
      await frame();
      await frame();
      times.push(performance.now() - t0);
      stillEditing('select-all');
      if (floorplan.editSelection.length !== total) throw new Error(`select-all selected ${floorplan.editSelection.length} of ${total} items`);
    }
    clearSelection();
    await settled();
    return { times };
  }

  async function zoomAllSelected() {
    const total = floorplan.plan.furniture.length;
    clearSelection();
    selectEverything();
    if (floorplan.editSelection.length !== total) throw new Error(`select-all selected ${floorplan.editSelection.length} of ${total} items`);
    await settled();
    const result = await zoom();
    stillEditing('the zoom with everything selected');
    return result;
  }

  // The editor's close handler reloads the floor, but only after re-reading
  // the catalogue. Returning before that reload has begun would let it
  // restart the build in the middle of the next measurement.
  async function leaveEditor() {
    document.querySelector('#edit-discard').click();
    const began = performance.now();
    while (floorplan.state.build >= 1) {
      if (performance.now() - began > 10000) throw new Error('the floor did not reload within 10 s of discarding the layout edit');
      await frame();
    }
    await built();
    if (floorplan.editing) throw new Error('the layout editor did not close');
  }

  async function load(id) {
    const t0 = performance.now();
    await floorplan.loadPlan(id);
    await frame();
    const firstPictureMs = performance.now() - t0;
    await built();
    await settled();
    return { firstPictureMs };
  }

  async function idle(frames = 60) {
    const intervals = [];
    let previous = await frame();
    while (intervals.length < frames) {
      const now = await frame();
      intervals.push(now - previous);
      previous = now;
    }
    return intervals;
  }

  function describe() {
    const plan = floorplan.plan;
    const { prisms, faces } = floorplan.stats;
    return {
      userAgent: navigator.userAgent,
      hardwareConcurrency: navigator.hardwareConcurrency ?? null,
      deviceMemory: navigator.deviceMemory ?? null,
      deviceScaleFactor: devicePixelRatio,
      renderer: floorplan.renderer ?? 'svg',
      counts: {
        walls: plan.walls.length, furniture: plan.furniture.length, spaces: plan.rooms.length, prisms, faces,
        // For information only: no metric and no check may depend on how the
        // picture is drawn.
        svgPaths: document.querySelectorAll('#stage path').length,
      },
    };
  }

  return {
    settled, reset, chooseSkin, idle, describe, pan, zoom, hover, wallSlider, rotate, build,
    openEditor, editDrag, selectAll, zoomAllSelected, leaveEditor, load,
  };
}

const round = (value) => (value === null || value === undefined ? null : Math.round(value * 100) / 100);

async function run(options) {
  let baseline = null;
  if (options.baseline) {
    try {
      baseline = JSON.parse(await readFile(options.baseline, 'utf8'));
      if (typeof baseline.metrics !== 'object' || baseline.metrics === null) throw new Error('it has no metrics');
    } catch (err) {
      throw new Stop(`cannot read the baseline ${options.baseline}: ${err.message}`);
    }
  }

  const debug = `http://127.0.0.1:${process.env.SPACEWEAVE_CHROME_DEBUG_PORT || 9267}`;
  let version;
  try {
    version = await (await fetch(`${debug}/json/version`)).json();
  } catch (err) {
    throw new Stop(`no Chrome is listening on ${debug}: start one with --remote-debugging-port and a fresh --user-data-dir (${err.message})`);
  }
  const browser = await connect(version.webSocketDebuggerUrl);
  let page, targetId;
  try {
    ({ targetId } = await browser.call('Target.createTarget', { url: 'about:blank' }));
    const tabs = await (await fetch(`${debug}/json/list`)).json();
    page = await connect(tabs.find((tab) => tab.id === targetId).webSocketDebuggerUrl);
    const evaluate = async (expression) => {
      const result = await page.call('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
      if (result.exceptionDetails) {
        throw new Stop(result.exceptionDetails.exception?.description ?? result.exceptionDetails.text);
      }
      return result.result.value;
    };
    const kit = (call) => evaluate(`trialKit.${call}`);
    await page.call('Page.enable');
    await page.call('Runtime.enable');
    const [width, height] = VIEWPORT;
    await page.call('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: options.scale, mobile: false });

    // The site's own query string is kept, so a parameter such as the
    // renderer's reaches the page.
    const url = new URL(options.site);
    url.searchParams.set('plan', PLAN);
    url.searchParams.set('skin', 'model');
    await page.call('Page.navigate', { url: url.href });
    let ready = false;
    for (let i = 0; i < 300 && !ready; i++) {
      ready = await evaluate(`Boolean(globalThis.floorplan) && floorplan.plan?.SOURCE.title === 'Large floor' && floorplan.state.build >= 1 && !floorplan.state.moving`);
      if (!ready) await new Promise((resolve) => setTimeout(resolve, 100));
    }
    if (!ready) {
      throw new Stop(`the large floor did not load at ${url.href}: the trial needs the example plan "${PLAN}" (MEAS-01) and the page's trial hooks`);
    }
    await evaluate(`globalThis.trialKit = (${trialKit})(); trialKit.settled()`);

    const idle = summarise(await kit('idle()'));
    if (1000 / idle.fps > IDLE_FRAME_MS) {
      throw new Stop(`the tab is being throttled: it idles at ${idle.fps.toFixed(1)} frames a second. Its window is hidden, minimised or on a slow display; make it visible and run again.`);
    }
    const about = await kit('describe()');

    const metrics = Object.fromEntries(metricKeys(options.skins).map((key) => [key, null]));
    const record = (action, skin, values) => {
      for (const [measure, value] of Object.entries(values)) {
        const key = `${action}.${skin}.${measure}`;
        if (key in metrics) metrics[key] = round(value);
      }
      console.error(`  ${action}.${skin}: ${Object.entries(values).map(([m, v]) => `${m} ${v === null ? '-' : v.toFixed(1)}`).join(', ')}`);
    };
    const frames = ({ intervals, renderMs }) => {
      const { fps, p95FrameMs, maxFrameMs } = summarise(intervals);
      return { fps, p95FrameMs, maxFrameMs, renderMs };
    };
    const zoomFactors = [];
    const zoomed = (result) => { zoomFactors.push(result.zoomFactor); return frames(result); };
    // An action left out is not run at all and its metrics stay null: a
    // renderer that cannot yet do one of them is measured on the rest.
    const chosen = (name) => options.actions.includes(name);

    if (chosen('pan') || chosen('zoom')) {
      for (const skin of options.skins) {
        await kit(`chooseSkin(${JSON.stringify(skin)})`);
        if (chosen('pan')) {
          await kit('reset()');
          record('pan', skin, frames(await kit('pan()')));
        }
        if (chosen('zoom')) {
          await kit('reset()');
          record('zoom', skin, zoomed(await kit('zoom()')));
        }
      }
    }
    await kit(`chooseSkin('model')`);
    for (const action of ['hover', 'wallSlider', 'rotate', 'build'].filter(chosen)) {
      await kit('reset()');
      record(action, 'model', frames(await kit(`${action}()`)));
    }

    if (['editDrag', 'selectAll', 'zoomAllSelected'].some(chosen)) {
      await kit('reset()');
      await kit('openEditor()');
      if (chosen('editDrag')) record('editDrag', 'model', frames(await kit('editDrag()')));
      if (chosen('selectAll')) {
        const { times } = await kit('selectAll()');
        record('selectAll', 'model', { nextFrameMs: [...times].sort((a, b) => a - b)[1] });
      }
      if (chosen('zoomAllSelected')) record('zoomAllSelected', 'model', zoomed(await kit('zoomAllSelected()')));
      await kit('leaveEditor()');
    }

    if (chosen('load')) {
      await kit('reset()');
      record('load', 'model', await kit(`load(${JSON.stringify(PLAN)})`));
    }

    if (page.errors.length) throw new Stop(`the page threw:\n${page.errors.join('\n')}`);

    let budgets;
    try { budgets = checkBudgets(metrics, options.budgets); } catch (err) { throw new Stop(err.message); }
    const result = {
      schema: 1,
      recordedAt: new Date().toISOString(),
      browser: version.Browser,
      userAgent: about.userAgent,
      hardwareConcurrency: about.hardwareConcurrency,
      deviceMemory: about.deviceMemory,
      viewport: VIEWPORT,
      deviceScaleFactor: about.deviceScaleFactor,
      plan: PLAN,
      renderer: about.renderer,
      counts: about.counts,
      idleFps: round(idle.fps),
      zoomFactor: zoomFactors.length ? round(Math.min(...zoomFactors)) : null,
      metrics,
      budgets,
      baseline: baseline ? { file: options.baseline, recordedAt: baseline.recordedAt ?? null } : null,
    };
    await mkdir(dirname(options.output), { recursive: true });
    await writeFile(options.output, `${JSON.stringify(result, null, 2)}\n`);

    console.log(markdownTable(compare(metrics, baseline?.metrics ?? {}), budgets));
    const missed = budgets.filter((row) => !row.ok).length;
    console.log(missed ? `FAIL: ${missed} budget(s) missed` : 'PASS');
    return missed ? 1 : 0;
  } catch (err) {
    // A page error is the likelier cause of whatever stopped the run.
    if (page?.errors.length && !err.message.startsWith('the page threw')) err.message += `\nthe page threw:\n${page.errors.join('\n')}`;
    throw err;
  } finally {
    if (targetId) await browser.call('Target.closeTarget', { targetId });
    page?.close();
    browser.close();
  }
}

try {
  process.exitCode = await run(parseArgs(process.argv.slice(2)));
} catch (err) {
  console.error(err.message);
  process.exitCode = err.status ?? 2;
}
