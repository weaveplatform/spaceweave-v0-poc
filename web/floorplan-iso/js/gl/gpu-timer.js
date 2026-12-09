// How long the graphics card spent on each paint's draw calls, for the
// performance overlay. A timer query's answer arrives frames after the paint
// it measured, so each paint first collects whatever earlier ones have
// finished and then starts its own query; an idle page paints nothing and so
// reports nothing, which is the truth.
//
// The extension is often hidden or coarsened against timing attacks (most
// browsers other than Chrome); without it, or without anyone listening, there
// is no timer at all and the renderer makes no query call.

const EXTENSION = 'EXT_disjoint_timer_query_webgl2';
// Enough for the few frames a result takes to arrive. Past this the card is
// not answering (results unavailable), and starting more would only pile up
// queries that are then all thrown away together.
const MAX_PENDING = 4;

// onGpu(ms) is given each paint's time. active() says whether anyone is
// looking: the overlay measures only while open, so a closed one costs no
// query.
export function createGpuTimer(gl, { onGpu, active = () => true } = {}) {
  if (!onGpu) return null;
  const ext = gl.getExtension(EXTENSION);
  if (!ext) return null;

  // Oldest first: results become available in submission order.
  let pending = [];
  let query = null;
  // A begin skipped (closed overlay, queue full) must not be followed by an
  // endQuery, which with no query running is INVALID_OPERATION.
  let open = false;

  function begin() {
    if (!active() || pending.length >= MAX_PENDING) return;
    query = gl.createQuery();
    gl.beginQuery(ext.TIME_ELAPSED_EXT, query);
    open = true;
  }

  function end() {
    if (!open) return;
    gl.endQuery(ext.TIME_ELAPSED_EXT);
    pending.push(query);
    query = null;
    open = false;
  }

  function dropAll() {
    for (const q of pending) gl.deleteQuery(q);
    pending = [];
  }

  function poll() {
    // Reading the flag clears it, so it is read once per poll. A disjoint
    // event (the card was reset, throttled or switched) makes every result
    // in flight meaningless, not just one.
    if (gl.getParameter(ext.GPU_DISJOINT_EXT)) {
      dropAll();
      return;
    }
    while (pending.length) {
      const q = pending[0];
      // A lost context answers null, which is not a result.
      if (gl.getQueryParameter(q, gl.QUERY_RESULT_AVAILABLE) !== true) break;
      const ns = gl.getQueryParameter(q, gl.QUERY_RESULT);
      gl.deleteQuery(q);
      pending.shift();
      onGpu(ns / 1e6);
    }
  }

  // After a context loss the queries belong to the dead context, and deleting
  // them on the new one would be an error, so they are only forgotten.
  function reset() {
    pending = [];
    query = null;
    open = false;
  }

  return { begin, end, poll, reset, destroy: dropAll };
}
