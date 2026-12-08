// Which renderer draws the floor. It is apart from the scene so a Node test
// can call it.

// The names createScene has a renderer for.
export const IMPLEMENTED = Object.freeze(['svg', 'webgl']);

// The renderer for this page load. Only the URL can ask for another one, and
// nothing is stored: an experimental renderer must not stick to a browser.
export function chooseRenderer({ search, webgl2 }) {
  const asked = new URLSearchParams(search).get('renderer');
  return asked === 'webgl' && webgl2 && IMPLEMENTED.includes('webgl') ? 'webgl' : 'svg';
}

export function knownRenderer(name) {
  if (!IMPLEMENTED.includes(name)) throw new Error(`unknown renderer: ${name}`);
  return name;
}
