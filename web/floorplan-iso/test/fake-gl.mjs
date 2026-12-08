// A stand-in for a WebGL2 context that records what it is asked to do, so a
// test can say which calls a change of state costs without a graphics card.

export function createFakeGl() {
  const calls = [];
  const constants = new Map();
  let made = 0;
  const record = (name, args) => { calls.push({ name, args }); };
  const loseContext = {
    loseContext() { record('loseContext', []); },
    restoreContext() { record('restoreContext', []); },
  };
  const own = { calls, canvas: { width: 300, height: 150 } };
  return new Proxy(own, {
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
        if (name === 'getExtension') return args[0] === 'WEBGL_lose_context' ? loseContext : null;
        if (name === 'getUniformLocation') return { uniform: args[1] };
        if (name === 'getParameter') return 4096;
        if (name === 'isContextLost') return false;
        return undefined;
      };
    },
  });
}
