import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { BRAND_TOKENS, BUILTIN_THEMES } from '../js/brand/tokens.js';
import {
  applyTheme, AUTO, CHOICE_KEY, effectiveMode, readChoice, remember, resolveTheme, THEMES_KEY,
} from '../js/brand/theme.js';

const css = readFileSync(new URL('../styles.css', import.meta.url), 'utf8');
const bootSource = readFileSync(new URL('../js/brand/boot.js', import.meta.url), 'utf8');

// A stand-in for <html>: just the attributes.
function element() {
  const attrs = new Map();
  return {
    attrs,
    setAttribute: (k, v) => attrs.set(k, String(v)),
    removeAttribute: (k) => attrs.delete(k),
    getAttribute: (k) => attrs.get(k) ?? null,
  };
}

function memoryStorage(seed = {}) {
  const data = new Map(Object.entries(seed));
  return {
    data,
    getItem: (k) => (data.has(k) ? data.get(k) : null),
    setItem: (k, v) => data.set(k, String(v)),
  };
}

const ACME = [...BUILTIN_THEMES, { id: 'acme-dark', title: 'Acme dark', mode: 'dark' }];

test('every brand token has a default in :root, and each is a distinct variable', () => {
  const at = css.indexOf(':root {');
  const root = css.slice(at, css.indexOf('\n}', at));
  const vars = Object.values(BRAND_TOKENS);
  assert.equal(new Set(vars).size, vars.length);
  for (const v of vars) assert.match(root, new RegExp(`\\n\\s*${v}:`), `:root is missing ${v}`);
});

test('the stylesheet switches mode on data-theme-mode, as boot.js and applyTheme set it', () => {
  assert.doesNotMatch(css, /data-theme=/, 'the old data-theme attribute is gone');
  assert.match(css, /:root\[data-theme-mode="dark"\] \{/);
  assert.match(css, /:root:not\(\[data-theme-mode="light"\]\) \{/, 'Auto still follows the system unless light is picked');
});

test('resolveTheme: a theme gives its id and mode; Auto, nothing or a gone theme gives neither', () => {
  assert.deepEqual(resolveTheme('dark'), { name: 'dark', mode: 'dark' });
  assert.deepEqual(resolveTheme('acme-dark', ACME), { name: 'acme-dark', mode: 'dark' });
  for (const choice of [AUTO, null, 'acme-dark']) assert.deepEqual(resolveTheme(choice), { name: null, mode: null });
});

test('applyTheme sets both attributes, and Auto clears them', () => {
  const root = element();
  applyTheme(root, { name: 'acme-dark', mode: 'dark' });
  assert.deepEqual(Object.fromEntries(root.attrs), { 'data-theme-name': 'acme-dark', 'data-theme-mode': 'dark' });
  applyTheme(root, resolveTheme(AUTO));
  assert.equal(root.attrs.size, 0);
});

test('effectiveMode is the theme\'s mode, or the system\'s under Auto', () => {
  assert.equal(effectiveMode({ mode: 'light' }, true), 'light');
  assert.equal(effectiveMode({ mode: null }, true), 'dark');
  assert.equal(effectiveMode({ mode: null }, false), 'light');
});

test('the choice is remembered with the themes boot.js needs, and storage failures fall back to Auto', () => {
  const storage = memoryStorage();
  assert.equal(readChoice(storage), AUTO);
  remember(storage, 'acme-dark', ACME);
  assert.equal(readChoice(storage), 'acme-dark');
  assert.deepEqual(JSON.parse(storage.data.get(THEMES_KEY)).at(-1), { id: 'acme-dark', mode: 'dark' });
  const broken = { getItem() { throw new Error('blocked'); }, setItem() { throw new Error('blocked'); } };
  assert.equal(readChoice(broken), AUTO);
  assert.doesNotThrow(() => remember(broken, 'dark', ACME));
  assert.equal(readChoice(undefined), AUTO);
});

// boot.js runs as a classic script against document and window.
function boot(storage) {
  const root = element();
  const win = { get localStorage() { if (!storage) throw new Error('blocked'); return storage; } };
  vm.runInNewContext(bootSource, { document: { documentElement: root }, window: win });
  return Object.fromEntries(root.attrs);
}

test('boot.js puts the remembered theme on <html> before the page paints', () => {
  // What theme.js stores, boot.js reads: the two agree on the keys.
  const storage = memoryStorage();
  remember(storage, 'acme-dark', ACME);
  assert.deepEqual(boot(storage), { 'data-theme-name': 'acme-dark', 'data-theme-mode': 'dark' });
  assert.deepEqual(boot(memoryStorage({ [CHOICE_KEY]: 'light' })), { 'data-theme-name': 'light', 'data-theme-mode': 'light' });
});

test('boot.js leaves Auto for Auto, unknown themes, bad modes, a corrupt cache or blocked storage', () => {
  for (const seed of [
    {},
    { [CHOICE_KEY]: AUTO },
    { [CHOICE_KEY]: 'gone' },
    { [CHOICE_KEY]: 'odd', [THEMES_KEY]: '[{"id":"odd","mode":"sepia"}]' },
    { [CHOICE_KEY]: 'acme-dark', [THEMES_KEY]: '{not json' },
  ]) assert.deepEqual(boot(memoryStorage(seed)), {}, JSON.stringify(seed));
  assert.deepEqual(boot(null), {});
});

test('the page loads boot.js before its stylesheet', () => {
  const html = readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  const bootAt = html.indexOf('src="js/brand/boot.js"');
  assert.ok(bootAt > 0 && bootAt < html.indexOf('href="styles.css"'));
});
