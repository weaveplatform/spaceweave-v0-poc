// The performance overlay: Alt+Shift+D (or ?debug=1) opens a panel over the
// floor that graphs the last minute of frame time, render time, the graphics
// card's time, JavaScript heap and long tasks. It measures only while open, so a closed overlay costs
// the page one function call per render and nothing per frame. Its Server
// section streams the server's own readings, only while its switch is on.
import { signInUrl } from '../auth/model.js';
import { BUCKETS, BUCKET_MS, createTimeline, summary } from './timeline.js';
import { describeReading, parseEvents, refusal } from './server.js';

// The pan and zoom budget from ADR 0016: a p95 frame over it is too slow.
export const FRAME_BUDGET_MS = 34;
const REDRAW_MS = 250; // one redraw per bucket; faster would only cost frames
const BLUE = '#4f8cff';
const ORANGE = '#ff9433';
const RED = '#ff5d5d';
const GREEN = '#3ecf8e';

const RESOURCES_URL = '/operator/v1/runtime/resources';
// The server also sends retry: 3000; the overlay keeps its own copy because
// fetch, unlike EventSource, does not act on it.
const RETRY_MS = 3000;
const SERVER_OFF = "Off. Turn on to stream the server's memory and CPU once a second.";
// One bucket a second for one reading a second, so the line has no gaps.
const serverTimeline = () => createTimeline({ fold: 'last', bucketMs: 1000, buckets: 60 });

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
  // The Server section: stream is the AbortController of the request in
  // flight, or of the one a pending reconnect (retryId) replaces.
  let serverMemory = serverTimeline(), serverCpu = serverTimeline();
  let serverLatest = null, stream = null, retryId = 0;

  function build() {
    panel = document.createElement('aside');
    panel.className = 'debug-overlay';
    panel.setAttribute('aria-label', 'Performance');
    panel.innerHTML = `
      <header><strong>Performance</strong><span class="debug-hint">Alt+Shift+D</span><button type="button" aria-label="Close performance overlay">×</button></header>
      <section data-graph="frame"><div class="debug-values"><span><b style="color:${BLUE}"></b>Frame</span><span><b style="color:${ORANGE}"></b>Render</span><span><b style="color:${GREEN}"></b>GPU</span></div><canvas></canvas><p class="debug-note"></p></section>
      <section data-graph="heap"><div class="debug-values"><span><b style="color:${BLUE}"></b>JS heap</span><span><b style="color:${ORANGE}"></b>Long tasks</span></div><canvas></canvas><p class="debug-note"></p></section>
      <section data-graph="server" class="debug-server-off"><label class="debug-switch"><input type="checkbox"> Stream server readings</label><div class="debug-values"><span><b style="color:${BLUE}"></b>Memory</span><span><b style="color:${ORANGE}"></b>CPU</span></div><canvas></canvas><p class="debug-note">${SERVER_OFF}</p><dl class="debug-server"></dl></section>
      <dl class="debug-facts"></dl>`;
    panel.querySelector('header button').addEventListener('click', close);
    const serverSwitch = panel.querySelector('[data-graph="server"] input');
    serverSwitch.addEventListener('change', () => (serverSwitch.checked ? serverOn() : serverOff(SERVER_OFF)));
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
    // From the series, not BUCKETS, so the Server graph's 60 points span the
    // same width as the others' 240.
    const step = w / (a.length - 1);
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

    const [frameGraph, heapGraph, serverGraph] = panel.querySelectorAll('section');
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

    if (stream) drawServer(serverGraph, now);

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

  function drawServer(section, now) {
    serverMemory.tick(now); serverCpu.tick(now);
    plot(section.querySelector('canvas'), [serverMemory.series(), serverCpu.series()], { floorA: 50, floorB: 10 });
    const [mv, cv] = section.querySelectorAll('b');
    mv.textContent = `${fmt(serverLatest ? serverLatest.memoryMb : null, 0)} MB`;
    cv.textContent = `${fmt(serverLatest ? serverLatest.cpuPercent : null)} %`;
    section.querySelector('.debug-server').replaceChildren(...(serverLatest?.facts ?? []).flatMap(([k, v]) => {
      const dt = document.createElement('dt'); dt.textContent = k;
      const dd = document.createElement('dd'); dd.textContent = v;
      return [dt, dd];
    }));
  }

  // The Server section's note, and whether its graph and facts show.
  function serverSays(text, { on }) {
    const section = panel?.querySelector('[data-graph="server"]');
    if (!section) return;
    section.classList.toggle('debug-server-off', !on);
    section.querySelector('input').checked = on;
    section.querySelector('.debug-note').textContent = text;
  }

  function serverOn() {
    serverMemory = serverTimeline(); serverCpu = serverTimeline();
    serverLatest = null;
    serverSays('Connecting…', { on: true });
    connect();
  }

  // Ends the stream and any pending reconnect. An aborted fetch rejects with
  // AbortError, which connect() recognises by its controller and ignores.
  function stopStream() {
    stream?.abort(); stream = null;
    clearTimeout(retryId); retryId = 0;
  }

  function serverOff(text) {
    stopStream();
    serverSays(text, { on: false });
  }

  function lost(ctl) {
    ctl.abort();
    if (stream !== ctl) return;
    serverSays('Connection lost. Retrying…', { on: true });
    retryId = setTimeout(connect, RETRY_MS);
  }

  async function connect() {
    retryId = 0;
    const ctl = new AbortController();
    stream = ctl;
    let response;
    try {
      response = await fetch(RESOURCES_URL, { credentials: 'same-origin', cache: 'no-store', signal: ctl.signal });
    } catch {
      if (!ctl.signal.aborted) lost(ctl);
      return;
    }
    if (response.status !== 200) {
      let type;
      try { type = (await response.json())?.type; } catch { /* not a problem body: a proxy's page */ }
      if (stream !== ctl) return;
      if (response.status === 401) location.assign(signInUrl(location));
      serverOff(refusal(response.status, type));
      return;
    }
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    const parse = parseEvents();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        for (const { event, data } of parse(decoder.decode(value, { stream: true }))) {
          if (stream !== ctl) return;
          if (event === 'reading') {
            serverLatest = describeReading(JSON.parse(data));
            // Stamped on arrival, not at the reading's at: the server's clock
            // is not this page's.
            const at = performance.now();
            serverMemory.add(at, serverLatest.memoryMb);
            if (serverLatest.cpuPercent !== null) serverCpu.add(at, serverLatest.cpuPercent);
            serverSays('Memory in RAM and CPU over the last 60 s.', { on: true });
          } else if (event === 'end') {
            ctl.abort();
            if (JSON.parse(data).reason === 'shutdown') { serverOff('The server stopped.'); return; }
            // time-limit: the server caps how long one stream lasts, so
            // carry on with a new one straight away.
            connect();
            return;
          }
        }
      }
    } catch {
      // A broken connection or an unreadable reading: treated as lost below.
    }
    // A body that ends without an end event was cut off, not finished.
    if (stream === ctl && !ctl.signal.aborted) lost(ctl);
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
    stopStream();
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
