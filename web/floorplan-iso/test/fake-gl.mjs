// A stand-in for a WebGL2 context that records what it is asked to do, so a
// test can say which calls a change of state costs without a graphics card.
//
// With timer: true it also offers GPU timer queries, whose answers a test
// steers: gl.disjoint is what GPU_DISJOINT_EXT reads, gl.available whether a
// query's result has arrived, and every result is 2 ms.

const TIMER = { TIME_ELAPSED_EXT: 0x88BF, GPU_DISJOINT_EXT: 0x8FBB };
const TIMER_RESULT_NS = 2_000_000;

export function createFakeGl({ timer = false } = {}) {
  const calls = [];
  const constants = new Map();
  let made = 0;
  const record = (name, args) => { calls.push({ name, args }); };
  const loseContext = {
    loseContext() { record('loseContext', []); },
    restoreContext() { record('restoreContext', []); },
  };
  const own = { calls, canvas: { width: 300, height: 150 }, disjoint: false, available: true };
  const extension = (name) => {
    if (name === 'WEBGL_lose_context') return loseContext;
    if (timer && name === 'EXT_disjoint_timer_query_webgl2') return TIMER;
    return null;
  };
  const proxy = new Proxy(own, {
    get(target, name) {
      if (name in target) return target[name];
      // A proxy that answers to `then` would be taken for a promise.
      if (typeof name !== 'string' || name === 'then') return undefined;
      // Distinct numbers, so a call made with the wrong constant is seen.
      if (/^[A-Z][A-Z0-9_]*$/.test(name)) {
        if (!constants.has(name)) constants.set(name, 0x8000 + constants.size);
        return constants.get(name);
      }
      return (...args) => {
        record(name, args);
        if (name.startsWith('create')) return { made: name.slice('create'.length), id: ++made };
        if (name === 'getShaderParameter' || name === 'getProgramParameter') return true;
        if (name === 'getExtension') return extension(args[0]);
        if (name === 'getUniformLocation') return { uniform: args[1] };
        if (name === 'getParameter') return timer && args[0] === TIMER.GPU_DISJOINT_EXT ? target.disjoint : 4096;
        if (name === 'getQueryParameter') {
          if (args[1] === proxy.QUERY_RESULT_AVAILABLE) return target.available;
          if (args[1] === proxy.QUERY_RESULT) return TIMER_RESULT_NS;
        }
        if (name === 'isContextLost') return false;
        return undefined;
      };
    },
  });
  return proxy;
}
