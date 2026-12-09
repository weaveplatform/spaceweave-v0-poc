// The performance overlay: Alt+Shift+D (or ?debug=1) opens a panel over the
// floor that graphs the last minute of frame time, render time, the graphics
// card's time, JavaScript heap and long tasks. It measures only while open, so a closed overlay costs
// the page one function call per render and nothing per frame.
import { BUCKETS, BUCKET_MS, createTimeline, summary } from './timeline.js';

// The pan and zoom budget from ADR 0016: a p95 frame over it is too slow.
export const FRAME_BUDGET_MS = 34;
const REDRAW_MS = 250; // one redraw per bucket; faster would only cost frames
const BLUE = '#4f8cff';
const ORANGE = '#ff9433';
const RED = '#ff5d5d';
const GREEN = '#3ecf8e';

// The shortcut reads event.code, not event.key: on a Mac, Option turns the D
// into "∂", and on other layouts the letter may move.
export const isToggle = (event) => event.code === 'KeyD' && event.altKey && event.shiftKey && !event.ctrlKey && !event.metaKey;

const fmt = (v, digits = 1) => (v === null ? '–' : v.toFixed(digits));

// gpuTimed() says whether the page's renderer reports GPU time at all; a
// renderer that cannot shows n/a rather than a value that never comes.
export function createDebugOverlay({
  host = document.body, info = () => ({}), search = location.search, gpuTimed = () => false,
} = {}) {
  const frames = createTimeline({ fold: 'max' });
  const renders = createTimeline({ fold: 'sum' });
  const gpus = createTimeline({ fold: 'sum' });
  const heap = createTimeline({ fold: 'last' });
  const longTasks = createTimeline({ fold: 'sum' });
  let panel = null, frameId = 0, redrawId = 0, lastFrame = null, observer = null;

  function build() {
    panel = document.createElement('aside');
    panel.className = 'debug-overlay';
    panel.setAttribute('aria-label', 'Performance');
    panel.innerHTML = `
      <header><strong>Performance</strong><span class="debug-hint">Alt+Shift+D</span><button type="button" aria-label="Close performance overlay">×</button></header>
      <section data-graph="frame"><div class="debug-values"><span><b style="color:${BLUE}"></b>Frame</span><span><b style="color:${ORANGE}"></b>Render</span><span><b style="color:${GREEN}"></b>GPU</span></div><canvas></canvas><p class="debug-note"></p></section>
      <section data-graph="heap"><div class="debug-values"><span><b style="color:${BLUE}"></b>JS heap</span><span><b style="color:${ORANGE}"></b>Long tasks</span></div><canvas></canvas><p class="debug-note"></p></section>
      <dl class="debug-facts"></dl>`;
    panel.querySelector('button').addEventListener('click', close);
    host.append(panel);
  }

  // One graph: two series on their own scales, filled like a system monitor,
  // with the peak in the corner and an optional dashed limit on the first. An
  // optional third series shares the second's scale, so the two can be
  // compared by height (Render's JavaScript time against the GPU's).
  function plot(canvas, [a, b, c = null], { limit = null, floorA = 1, floorB = 1 } = {}) {
    const dpr = devicePixelRatio || 1;
    const w = canvas.clientWidth, h = canvas.clientHeight;
    if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
      canvas.width = Math.round(w * dpr); canvas.height = Math.round(h * dpr);
    }
    const g = canvas.getContext('2d');
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, h);
    const step = w / (BUCKETS - 1);
    const scaleA = Math.max(floorA, limit ? limit * 1.25 : 0, summary(a).peak ?? 0);
    const scaleB = Math.max(floorB, summary(b).peak ?? 0, c ? summary(c).peak ?? 0 : 0);
    const line = (series, scale, colour) => {
      g.beginPath();
      let open = false;
      series.forEach((v, i) => {
        if (v === null) { open = false; return; }
        const y = h - (v / scale) * (h - 2);
        if (open) g.lineTo(i * step, y); else { g.moveTo(i * step, y); open = true; }
      });
      g.strokeStyle = colour; g.lineWidth = 1.25; g.stroke();
      g.fillStyle = `${colour}33`;
      series.forEach((v, i) => {
        if (v === null) return;
        const y = h - (v / scale) * (h - 2);
        g.fillRect(i * step - step / 2, y, step, h - y);
      });
    };
    line(b, scaleB, ORANGE);
    if (c) line(c, scaleB, GREEN);
    line(a, scaleA, BLUE);
    if (limit) {
      const y = h - (limit / scaleA) * (h - 2);
      g.setLineDash([3, 3]); g.strokeStyle = RED; g.lineWidth = 1;
      g.beginPath(); g.moveTo(0, y); g.lineTo(w, y); g.stroke(); g.setLineDash([]);
    }
    return { scaleA, scaleB };
  }

  function redraw() {
    const now = performance.now();
    sampleHeap();
    for (const t of [frames, renders, gpus, heap, longTasks]) t.tick(now);
    const f = frames.series(), r = renders.series(), m = heap.series(), l = longTasks.series();
    const gs = gpus.series();
    const fs = summary(f), rs = summary(r), ms = summary(m);

    const [frameGraph, heapGraph] = panel.querySelectorAll('section');
    const [fv, rv, gv] = frameGraph.querySelectorAll('b');
    fv.textContent = `${fmt(fs.latest)} ms`;
    rv.textContent = `${fmt(rs.latest)} ms`;
    // fmt shows – until the first result, which arrives a few frames after
    // the paint it measured.
    gv.textContent = gpuTimed() ? `${fmt(summary(gs).latest)} ms` : 'n/a';
    plot(frameGraph.querySelector('canvas'), [f, r, gs], { limit: FRAME_BUDGET_MS, floorA: 20, floorB: 5 });
    const over = fs.p95 !== null && fs.p95 > FRAME_BUDGET_MS;
    frameGraph.querySelector('.debug-note').innerHTML =
      `p95 <span class="${over ? 'debug-over' : ''}">${fmt(fs.p95)} ms</span> · peak ${fmt(fs.peak)} ms · ` +
      `${fs.latest ? Math.round(1000 / fs.latest) : '–'} fps · budget ${FRAME_BUDGET_MS} ms`;

    const [mv, lv] = heapGraph.querySelectorAll('b');
    const hasHeap = Boolean(performance.memory);
    mv.textContent = hasHeap ? `${fmt(ms.latest)} MB` : 'n/a';
    // Now, not the last task seen: a task a minute ago is not current load.
    lv.textContent = observer ? `${fmt(l[l.length - 1] ?? 0, 0)} ms` : 'n/a';
    plot(heapGraph.querySelector('canvas'), [m, l], { floorA: 10, floorB: 50 });
    const limitMb = hasHeap ? performance.memory.jsHeapSizeLimit / 2 ** 20 : null;
    heapGraph.querySelector('.debug-note').textContent = hasHeap
      ? `peak ${fmt(ms.peak)} MB of ${fmt(limitMb, 0)} MB · long tasks blocked ${fmt(sumOf(l), 0)} ms in the last minute`
      : 'This browser does not report its JavaScript heap; Chrome does.';

    let extra;
    // A fact the page cannot give yet (no floor loaded) must not stop the graphs.
    try { extra = info(); } catch { extra = {}; }
    const facts = { ...extra, 'DOM nodes': document.getElementsByTagName('*').length, 'Pixel ratio': devicePixelRatio, Window: `${BUCKETS * BUCKET_MS / 1000} s` };
    panel.querySelector('.debug-facts').replaceChildren(...Object.entries(facts).flatMap(([k, v]) => {
      const dt = document.createElement('dt'); dt.textContent = k;
      const dd = document.createElement('dd'); dd.textContent = String(v);
      return [dt, dd];
    }));
  }

  const sumOf = (series) => series.reduce((s, v) => s + (v ?? 0), 0);

  // Every animation frame, the gap since the last one. While the page is idle
  // this is the display's own interval; a long gap is a frame the page missed.
  function onFrame(t) {
    if (lastFrame !== null) frames.add(t, t - lastFrame);
    lastFrame = t;
    frameId = requestAnimationFrame(onFrame);
  }

  function sampleHeap() {
    if (performance.memory) heap.add(performance.now(), performance.memory.usedJSHeapSize / 2 ** 20);
  }

  function open() {
    if (panel) return;
    build();
    lastFrame = null;
    frameId = requestAnimationFrame(onFrame);
    redrawId = setInterval(redraw, REDRAW_MS);
    // Long tasks (50 ms or more on the main thread) are reported by Chrome
    // only; elsewhere the graph says n/a rather than showing a flat zero.
    try {
      observer = new PerformanceObserver((list) => {
        for (const entry of list.getEntries()) longTasks.add(entry.startTime, entry.duration);
      });
      observer.observe({ type: 'longtask' });
    } catch { observer = null; }
    redraw();
  }

  function close() {
    if (!panel) return;
    cancelAnimationFrame(frameId); clearInterval(redrawId);
    observer?.disconnect(); observer = null;
    panel.remove(); panel = null;
  }

  const toggle = () => (panel ? close() : open());
  document.addEventListener('keydown', (event) => {
    if (!isToggle(event)) return;
    event.preventDefault();
    toggle();
  });
  if (new URLSearchParams(search).get('debug') === '1') open();

  return {
    open, close, toggle,
    get isOpen() { return Boolean(panel); },
    // Called after each render with its JavaScript time. Kept only while
    // open, like everything else the overlay measures.
    render(ms) { if (panel) renders.add(performance.now(), ms); },
    // Called with the graphics card's time for a paint, frames after it.
    // Stamped on arrival: the paint's own time is not known here, and a few
    // frames' shift is well inside one bucket's width or two.
    gpu(ms) { if (panel) gpus.add(performance.now(), ms); },
  };
}
