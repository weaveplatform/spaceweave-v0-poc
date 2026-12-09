// Which renderer draws the floor. It is apart from the scene so a Node test
// can call it.

// The names createScene has a renderer for.
export const IMPLEMENTED = Object.freeze(['svg', 'webgl']);

// The renderer for this page load: WebGL wherever the browser has WebGL2,
// SVG where it has not or when the URL asks for it. Only renderer=svg is
// listened to: nothing in the URL can make a browser without WebGL2 try it,
// and any other value is a mistyped or outdated link that should still show
// the floor. Nothing is stored, so the choice never outlives the link.
export function chooseRenderer({ search, webgl2 }) {
  if (new URLSearchParams(search).get('renderer') === 'svg') return 'svg';
  return webgl2 ? 'webgl' : 'svg';
}

export function knownRenderer(name) {
  if (!IMPLEMENTED.includes(name)) throw new Error(`unknown renderer: ${name}`);
  return name;
}
