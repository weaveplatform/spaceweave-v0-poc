import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { BRAND_TOKENS, BUILTIN_THEMES } from '../js/brand/tokens.js';
import {
  applyTheme, AUTO, CHOICE_KEY, effectiveMode, readChoice, remember, resolveTheme, THEMES_KEY,
} from '../js/brand/theme.js';
import { createThemePicker } from '../js/brand/picker.js';
import { applyIdentity, identityView, loadBrand, themesFor } from '../js/brand/identity.js';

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

const SHA = 'a'.repeat(64);
const asset = (sha = SHA) => ({ url: `/api/v1/branding/assets/${sha}`, type: 'image/svg+xml', size: 1 });

test('identityView: Spaceweave without a brand, the brand\'s name and tagline with one', () => {
  assert.deepEqual(identityView(null), {
    name: 'Spaceweave', title: 'Spaceweave · Floor plans', tagline: 'Floor plan workspace', full: null, icon: null, support: null,
  });
  const v = identityView({ name: 'Acme Spaces', logos: {} });
  assert.equal(v.title, 'Acme Spaces · Floor plans');
  assert.equal(v.tagline, '', 'a named brand does not borrow Spaceweave\'s tagline');
  assert.equal(identityView({ tagline: 'Plans' }).name, 'Spaceweave');
});

test('identityView keeps only asset links and http(s) help links', () => {
  const v = identityView({
    logos: { full: asset(), icon: { url: 'https://evil.example/x.svg' } },
    support: { url: 'https://help.acme.example/a b' },
  });
  assert.equal(v.full, `/api/v1/branding/assets/${SHA}`);
  assert.equal(v.icon, null);
  assert.deepEqual(v.support, { url: 'https://help.acme.example/a%20b', label: 'Help' });
  for (const url of ['javascript:alert(1)', 'not a url', '']) {
    assert.equal(identityView({ support: { url } }).support, null, url);
  }
});

test('themesFor: the brand\'s themes replace Light and Dark; none keeps them', () => {
  assert.deepEqual(themesFor(null), BUILTIN_THEMES);
  assert.deepEqual(themesFor({ themes: [] }), BUILTIN_THEMES);
  assert.deepEqual(themesFor({ themes: [{ id: 'acme', title: 'Acme', mode: 'dark', tokens: { accent: '#fff' } }] }),
    [{ id: 'acme', title: 'Acme', mode: 'dark' }]);
});

// Just enough DOM for the masthead.
function fakeDoc() {
  const make = (tag) => {
    const el = {
      tag, attrs: {}, children: [], hidden: false, textContent: '', className: '', parent: null,
      setAttribute(k, v) { this.attrs[k] = String(v); },
      append(...kids) { for (const k of kids) { k.parent = this; this.children.push(k); } },
      after(k) { const sib = this.parent.children; k.parent = this.parent; sib.splice(sib.indexOf(this) + 1, 0, k); },
      remove() { const sib = this.parent.children; sib.splice(sib.indexOf(this), 1); },
      querySelector(sel) {
        const match = (e) => (sel.startsWith('.') ? e.className === sel.slice(1) : e.tag === sel);
        for (const c of this.children) {
          if (match(c)) return c;
          const deep = c.querySelector(sel);
          if (deep) return deep;
        }
        return null;
      },
    };
    return el;
  };
  const brand = make('div');
  brand.className = 'brand';
  const mark = make('span'); mark.className = 'mark';
  brand.append(mark, make('h1'), make('p'));
  return {
    title: '', brand, mark,
    createElement: make,
    querySelector: (sel) => (sel === '.masthead .brand' ? brand : null),
  };
}

test('applyIdentity sets the text, swaps the hexagon for the logos, and adds the help link once', () => {
  const doc = fakeDoc();
  const icon = asset('b'.repeat(64));
  const view = identityView({ name: '<b>Acme</b>', tagline: 'Plans', logos: { full: asset(), icon }, support: { url: 'https://h.example', label: 'Help desk' } });
  applyIdentity(doc, view);
  applyIdentity(doc, view);
  assert.equal(doc.title, '<b>Acme</b> · Floor plans');
  assert.equal(doc.brand.querySelector('h1').textContent, '<b>Acme</b>', 'text, never markup');
  assert.equal(doc.mark.hidden, true);
  const pictures = doc.brand.children.filter((c) => c.className === 'logo');
  assert.equal(pictures.length, 1);
  const [source, img] = pictures[0].children;
  assert.equal(source.attrs.srcset, icon.url);
  assert.equal(img.attrs.src, `/api/v1/branding/assets/${SHA}`);
  const links = doc.brand.children.filter((c) => c.className === 'support-link');
  assert.equal(links.length, 1);
  assert.equal(links[0].attrs.rel, 'noopener noreferrer');

  // Back to no logos: the hexagon returns, the tagline hides.
  applyIdentity(doc, identityView({ name: 'Acme' }));
  assert.equal(doc.mark.hidden, false);
  assert.equal(doc.brand.querySelector('.logo'), null);
  assert.equal(doc.brand.querySelector('p').hidden, true);
  // An icon alone is the logo everywhere.
  applyIdentity(doc, identityView({ logos: { icon } }));
  assert.deepEqual(doc.brand.querySelector('.logo').children.map((c) => c.tag), ['img']);
});

test('loadBrand: the reply, or null for a static site or a failed request', async () => {
  const ok = { name: 'Acme' };
  assert.deepEqual(await loadBrand(async () => ({ ok: true, json: async () => ok })), ok);
  assert.equal(await loadBrand(async () => ({ ok: false })), null);
  assert.equal(await loadBrand(async () => { throw new TypeError('offline'); }), null);
});

test('index.html loads the brand\'s stylesheet after its own, and the favicon', () => {
  const html = readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  const own = html.indexOf('href="styles.css"');
  const brand = html.indexOf('href="/api/v1/branding/theme.css"');
  assert.ok(own > 0 && brand > own, 'theme.css must come after styles.css to override it');
  assert.match(html, /<link rel="icon" href="\/api\/v1\/branding\/favicon">/);
  assert.match(html, /<title>Spaceweave · Floor plans<\/title>/, 'identity.js builds titles with the same suffix');
});

// Enough of the DOM for the picker: elements that hold attributes and
// children, and listeners that are recorded but never fired.
function pickerDom() {
  const el = () => ({
    ...element(), dataset: {}, children: [], hidden: true, listeners: {},
    addEventListener(type, fn) { this.listeners[type] = fn; },
    replaceChildren(...kids) { this.children = kids; },
    querySelectorAll() { return this.children; },
  });
  globalThis.document = { createElement: el, addEventListener() {} };
  globalThis.window = { addEventListener() {} };
  return { button: el(), menu: el(), root: element() };
}

test('a brand theme picked earlier survives the page loading with only the built-in themes', () => {
  const { button, menu, root } = pickerDom();
  const storage = memoryStorage({ [CHOICE_KEY]: 'acme-dark' });
  // boot.js has already applied the pick from its cache.
  root.setAttribute('data-theme-name', 'acme-dark');
  root.setAttribute('data-theme-mode', 'dark');
  const changes = [];
  const picker = createThemePicker({ button, menu, root, storage, themes: BUILTIN_THEMES, onChange: (c) => changes.push(c) });
  assert.equal(root.getAttribute('data-theme-name'), 'acme-dark', 'left as boot.js set it');
  assert.equal(storage.getItem(CHOICE_KEY), 'acme-dark');
  assert.deepEqual(changes, []);

  picker.setThemes(ACME);
  assert.equal(picker.choice, 'acme-dark');
  assert.equal(root.getAttribute('data-theme-mode'), 'dark');
  assert.equal(menu.children.find((i) => i.getAttribute('aria-checked') === 'true').dataset.theme, 'acme-dark');

  // An edit that drops the theme shows Auto but keeps the pick for its return.
  picker.setThemes(BUILTIN_THEMES);
  assert.equal(picker.choice, AUTO);
  assert.equal(root.getAttribute('data-theme-name'), null);
  assert.equal(storage.getItem(CHOICE_KEY), 'acme-dark');
  picker.setThemes(ACME);
  assert.equal(picker.choice, 'acme-dark');

  picker.select('light');
  assert.equal(storage.getItem(CHOICE_KEY), 'light');
  assert.deepEqual(JSON.parse(storage.getItem(THEMES_KEY)).map((t) => t.id), ['light', 'dark', 'acme-dark']);
  assert.deepEqual(changes, ['acme-dark', 'auto', 'acme-dark', 'light']);
});
