// The admin page: the organisation's sites, buildings and floors, and the
// floor plans on each floor. Changes go to the operator API with the token
// the admin unlocked the page with; plans are read and imported through the
// product API, as the workbench does.
import { createApi } from '../api.js';
import { acceptAttr, checkFile } from '../formats.js';
import { createThemePicker } from '../brand/picker.js';
import { BUILTIN_THEMES } from '../brand/tokens.js';
import { applyIdentity, identityView, loadBrand, themesFor } from '../brand/identity.js';
import { createAdminClient } from './client.js';
import {
  TOKEN_KEY, MAX_NAME, MAX_ADDRESS, MIN_ORDINAL, MAX_ORDINAL,
  indexPlaces, trail, floorsOfPlans, unassigned, revisions, nextOrdinal,
  checkOrganisation, checkSite, checkBuilding, checkFloor, siteInput, explain,
} from './model.js';

const $ = (sel) => document.querySelector(sel);
const api = createApi();
const PLANS = 'plans'; // the tree item for every plan, assigned or not
const WORKING = new Set(['queued', 'converting', 'tracing']);

const state = {
  client: null,
  places: null,
  index: new Map(),
  plans: [],
  info: null,
  selected: location.hash.slice(1) || null,
  confirming: null, // the id whose delete is being confirmed
  poll: 0,
};

// ---- brand and theme, as on the floor plans page

const themePicker = createThemePicker({ button: $('#appearance-open'), menu: $('#appearance-menu'), themes: BUILTIN_THEMES });
loadBrand().then((brand) => {
  if (!brand) return;
  const view = identityView(brand);
  applyIdentity(document, view);
  // The identity's tagline describes the product; this page is its admin.
  const tagline = document.querySelector('.masthead .brand p');
  if (tagline) tagline.textContent = 'Administration';
  document.title = `${view.name} · Admin`;
  themePicker.setThemes(themesFor(brand));
});

// ---- small DOM helper

function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'text') el.textContent = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const c of children.flat()) if (c != null && c !== false) el.append(c);
  return el;
}

const field = (label, input, hint) => h('label', { class: 'field' }, h('span', { text: label }), input, hint && h('small', { class: 'hint', text: hint }));

// ---- status line

function say(message, error = false) {
  const el = $('#admin-status');
  el.textContent = message;
  el.classList.toggle('error', error);
}

// ---- unlock

function lock(message = '') {
  sessionStorage.removeItem(TOKEN_KEY);
  state.client = null;
  clearTimeout(state.poll);
  $('#unlock').hidden = false;
  $('#tree').hidden = true;
  $('#detail').hidden = true;
  $('#lock').hidden = true;
  $('#unlock-status').textContent = message;
  $('#unlock-status').classList.toggle('error', Boolean(message));
  $('#token').value = '';
  $('#token').focus();
}

async function unlock(token) {
  state.client = createAdminClient(token);
  try {
    await refresh();
  } catch (err) {
    lock(explain(err).message);
    return;
  }
  sessionStorage.setItem(TOKEN_KEY, token);
  $('#unlock').hidden = true;
  $('#tree').hidden = false;
  $('#detail').hidden = false;
  $('#lock').hidden = false;
  say('');
}

$('#unlock').addEventListener('submit', (e) => {
  e.preventDefault();
  const token = $('#token').value.trim();
  if (token) unlock(token);
});
$('#lock').addEventListener('click', () => lock());

// ---- data

async function listPlans() {
  const out = [];
  const seen = new Set();
  let cursor;
  do {
    const page = await api.list({ limit: 200, cursor });
    out.push(...page.plans);
    cursor = page.nextCursor;
    if (cursor && seen.has(cursor)) break;
    seen.add(cursor);
  } while (cursor);
  return out;
}

async function refresh() {
  const [places, plans, info] = await Promise.all([
    state.client.places(),
    listPlans().catch(() => []),
    state.info ? Promise.resolve(state.info) : api.info().catch(() => null),
  ]);
  state.places = places;
  state.index = indexPlaces(places);
  state.plans = plans;
  state.info = info;
  if (!state.selected || (state.selected !== PLANS && !state.index.has(state.selected))) {
    // Gone (just deleted, or a stale link): back to the organisation.
    state.selected = places.organisation.id;
    history.replaceState(null, '', `#${state.selected}`);
  }
  render();
  schedulePoll();
}

// Plans being traced change status on their own; keep the page in step
// while any is, as the floor plans page does.
function schedulePoll() {
  clearTimeout(state.poll);
  if (!state.client || !state.plans.some((p) => WORKING.has(p.status))) return;
  state.poll = setTimeout(() => {
    if (document.hidden) return schedulePoll();
    refresh().catch(() => schedulePoll());
  }, 3000);
}

// run sends one change, then reloads and says how it went.
async function run(change, done) {
  say('Saving…');
  try {
    const result = await change();
    state.confirming = null;
    await refresh();
    say(typeof done === 'function' ? done(result) : done);
    return result;
  } catch (err) {
    const { message, relock, reload } = explain(err);
    if (relock) return lock(message);
    if (reload) await refresh().catch(() => {});
    say(message, true);
    return null;
  }
}

function select(id) {
  state.selected = id;
  state.confirming = null;
  history.replaceState(null, '', `#${id}`);
  render();
  say('');
}

window.addEventListener('hashchange', () => {
  const id = location.hash.slice(1);
  if (id && id !== state.selected && (id === PLANS || state.index.has(id))) select(id);
});

// ---- tree

function render() {
  renderTree();
  renderDetail();
}

function renderTree() {
  const item = (id, label, kind, children = []) => h('li', {},
    h('button', {
      type: 'button', class: `tree-item tree-${kind}`, 'aria-current': state.selected === id ? 'true' : null,
      onclick: () => select(id),
    }, label),
    children.length ? h('ul', {}, children) : null);
  const org = state.places.organisation;
  const sites = (state.places.sites ?? []).map((s) => item(s.id, s.name, 'site',
    (s.buildings ?? []).map((b) => item(b.id, b.name, 'building',
      (b.floors ?? []).map((f) => item(f.id, f.name, 'floor'))))));
  const loose = unassigned(state.plans, state.index).length;
  $('#tree').replaceChildren(h('ul', { class: 'tree' },
    item(org.id, org.name, 'organisation', sites),
    item(PLANS, loose ? `Floor plans (${loose} unassigned)` : 'Floor plans', 'plans')));
}

// ---- detail

function renderDetail() {
  const detail = $('#detail');
  if (state.selected === PLANS) return detail.replaceChildren(...plansView());
  const node = state.index.get(state.selected);
  const crumbs = trail(state.index, state.selected).slice(0, -1)
    .map((n) => h('a', { href: `#${n.record.id}`, text: n.record.name }));
  const head = h('header', { class: 'detail-head' },
    crumbs.length ? h('nav', { class: 'crumbs', 'aria-label': 'Where' }, crumbs.flatMap((c, i) => (i ? [' › ', c] : [c]))) : null,
    h('h2', { id: 'detail-title', text: node.record.name }),
    h('p', { class: 'hint', text: { organisation: 'Organisation', site: 'Site', building: 'Building', floor: 'Floor' }[node.kind] }));
  const views = { organisation: organisationView, site: siteView, building: buildingView, floor: floorView };
  detail.replaceChildren(head, ...views[node.kind](node.record));
}

// form builds a form whose submit checks the values, then sends them.
function form(fields, { submit, check, send, done }) {
  const problems = h('ul', { class: 'problems', role: 'alert' });
  const el = h('form', { class: 'admin-form', novalidate: true }, fields, problems,
    h('div', { class: 'actions' }, h('button', { type: 'submit', class: 'primary', text: submit })));
  el.addEventListener('submit', async (e) => {
    e.preventDefault();
    const values = Object.fromEntries(new FormData(el));
    const found = check(values);
    problems.replaceChildren(...found.map((p) => h('li', { text: p })));
    if (found.length === 0) await run(() => send(values), done);
  });
  return el;
}

const input = (name, value = '', attrs = {}) => h('input', { name, value: value ?? '', type: 'text', ...attrs });

function remover(record, noun, del, blocked) {
  if (blocked) return h('p', { class: 'hint', text: blocked });
  if (state.confirming !== record.id) {
    return h('div', { class: 'actions' }, h('button', {
      type: 'button', class: 'danger', text: `Delete ${noun}…`,
      onclick: () => { state.confirming = record.id; renderDetail(); },
    }));
  }
  return h('div', { class: 'reject-form', role: 'group', 'aria-label': `Delete ${noun}` },
    h('p', { text: `Delete ${record.name}? This can't be undone.` }),
    h('div', { class: 'actions' },
      h('button', { type: 'button', class: 'danger', text: 'Delete', onclick: () => run(del, `${record.name} is deleted.`) }),
      h('button', { type: 'button', text: 'Cancel', onclick: () => { state.confirming = null; renderDetail(); } })));
}

function childList(title, items, empty) {
  return h('section', { class: 'detail-section' }, h('h3', { text: title }),
    items.length ? h('ul', { class: 'child-list' }, items.map(([id, label, extra]) => h('li', {},
      h('a', { href: `#${id}`, text: label }), extra ? h('span', { class: 'hint', text: ` ${extra}` }) : null)))
      : h('p', { class: 'hint', text: empty }));
}

function organisationView(org) {
  const sites = state.places.sites ?? [];
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return [
    form([
      field('Name', input('name', org.name, { required: true, maxlength: MAX_NAME })),
      field('Region', input('region', org.region, { maxlength: 40, placeholder: 'eu-west' }), 'Where its data is kept. Optional.'),
    ], {
      submit: 'Save',
      check: (v) => checkOrganisation({ name: v.name.trim(), region: v.region.trim() }),
      send: (v) => state.client.updateOrganisation(org.version, { name: v.name.trim(), ...(v.region.trim() ? { region: v.region.trim() } : {}) }),
      done: 'The organisation is saved.',
    }),
    childList('Sites', sites.map((s) => [s.id, s.name, s.timezone]), 'No sites yet.'),
    h('section', { class: 'detail-section' }, h('h3', { text: 'Add a site' }), siteForm({ timezone: zone }, 'Add site',
      (input) => state.client.createSite(input), (site) => { select(site.id); return `${site.name} is added.`; })),
  ];
}

function timezones() {
  const list = h('datalist', { id: 'timezones' });
  for (const z of Intl.supportedValuesOf?.('timeZone') ?? []) list.append(h('option', { value: z }));
  return list;
}

function siteForm(site, submit, send, done) {
  return form([
    field('Name', input('name', site.name, { required: true, maxlength: MAX_NAME })),
    field('Timezone', input('timezone', site.timezone, { required: true, list: 'timezones', placeholder: 'Europe/London' }), 'An IANA name, such as Europe/London.'),
    timezones(),
    field('Address', input('address', site.address, { maxlength: MAX_ADDRESS })),
    h('div', { class: 'field-row' },
      field('Latitude', input('latitude', site.latitude, { inputmode: 'decimal', placeholder: '51.5072' })),
      field('Longitude', input('longitude', site.longitude, { inputmode: 'decimal', placeholder: '-0.1276' }))),
  ], {
    submit,
    check: (v) => {
      const s = siteInput(v);
      return checkSite({ ...s, address: s.address ?? '', latitude: s.latitude ?? null, longitude: s.longitude ?? null });
    },
    send: (v) => send(siteInput(v)),
    done,
  });
}

function siteView(site) {
  const buildings = site.buildings ?? [];
  return [
    siteForm(site, 'Save', (input) => state.client.updateSite(site.id, site.version, input), 'The site is saved.'),
    childList('Buildings', buildings.map((b) => [b.id, b.name, plural((b.floors ?? []).length, 'floor')]), 'No buildings yet.'),
    h('section', { class: 'detail-section' }, h('h3', { text: 'Add a building' }), form([
      field('Name', input('name', '', { required: true, maxlength: MAX_NAME, placeholder: 'Tower A' })),
    ], {
      submit: 'Add building',
      check: (v) => checkBuilding({ name: v.name.trim() }),
      send: (v) => state.client.createBuilding(site.id, { name: v.name.trim() }),
      done: (b) => { select(b.id); return `${b.name} is added.`; },
    })),
    h('section', { class: 'detail-section' }, h('h3', { text: 'Delete' }), remover(site, 'site',
      () => state.client.deleteSite(site.id, site.version),
      buildings.length ? `Delete its ${plural(buildings.length, 'building')} first.` : null)),
  ];
}

function floorFields(floor) {
  return [
    field('Name', input('name', floor.name, { required: true, maxlength: MAX_NAME, placeholder: 'Level 1' })),
    field('Ordinal', input('ordinal', floor.ordinal, { type: 'number', min: MIN_ORDINAL, max: MAX_ORDINAL, step: 1, required: true }),
      'Orders the floors: 0 is the ground floor, negative numbers are below it.'),
  ];
}

const floorValues = (v) => ({ name: v.name.trim(), ordinal: v.ordinal === '' ? NaN : Number(v.ordinal) });

function buildingView(building) {
  const floors = building.floors ?? [];
  return [
    form([field('Name', input('name', building.name, { required: true, maxlength: MAX_NAME }))], {
      submit: 'Save',
      check: (v) => checkBuilding({ name: v.name.trim() }),
      send: (v) => state.client.updateBuilding(building.id, building.version, { name: v.name.trim() }),
      done: 'The building is saved.',
    }),
    childList('Floors', floors.map((f) => [f.id, f.name, f.current ? '· has a current plan' : '· no current plan']), 'No floors yet.'),
    h('section', { class: 'detail-section' }, h('h3', { text: 'Add a floor' }), form(floorFields({ name: '', ordinal: nextOrdinal(building) }), {
      submit: 'Add floor',
      check: (v) => checkFloor(floorValues(v)),
      send: (v) => state.client.createFloor(building.id, floorValues(v)),
      done: (f) => { select(f.id); return `${f.name} is added.`; },
    })),
    h('section', { class: 'detail-section' }, h('h3', { text: 'Delete' }), remover(building, 'building',
      () => state.client.deleteBuilding(building.id, building.version),
      floors.length ? `Delete its ${plural(floors.length, 'floor')} first.` : null)),
  ];
}

function statusBadge(entry) {
  return entry
    ? h('span', { class: 'status-badge', 'data-status': entry.status, text: entry.status })
    : h('span', { class: 'status-badge', text: 'deleted' });
}

function floorView(floor) {
  const revs = revisions(floor, state.plans);
  const rows = revs.map((r) => h('tr', {},
    h('td', {}, r.entry ? h('a', { href: `./?plan=${encodeURIComponent(r.id)}`, text: r.entry.title || r.id }) : r.id,
      r.current ? h('strong', { class: 'current-mark', text: ' · current' }) : null),
    h('td', {}, statusBadge(r.entry)),
    h('td', { text: r.assignedAt ? new Date(r.assignedAt).toLocaleString() : '' }),
    h('td', { class: 'row-actions' },
      r.canBeCurrent ? h('button', {
        type: 'button', text: 'Make current',
        onclick: () => run(() => state.client.assignPlan(floor.id, floor.version, r.id, true), 'The floor shows that plan now.'),
      }) : null,
      h('button', {
        type: 'button', text: 'Unassign',
        onclick: () => run(() => state.client.unassignPlan(floor.id, floor.version, r.id), 'The plan is off the floor; it is still in Floor plans.'),
      }))));
  const loose = unassigned(state.plans, state.index);
  const choose = h('select', { name: 'plan', 'aria-label': 'Floor plan' },
    h('option', { value: '', text: loose.length ? 'Choose a floor plan…' : 'No unassigned floor plans' }),
    loose.map((p) => h('option', { value: p.id, text: `${p.title || p.id} (${p.status})` })));
  const assign = h('form', { class: 'inline-form' }, choose,
    h('label', { class: 'check' }, h('input', { type: 'checkbox', name: 'current' }), ' make it current'),
    h('button', { type: 'submit', text: 'Assign', disabled: loose.length === 0 }));
  assign.addEventListener('submit', (e) => {
    e.preventDefault();
    const plan = state.plans.find((p) => p.id === choose.value);
    if (!plan) return say('Choose a floor plan first.', true);
    const current = assign.elements.current.checked;
    if (current && plan.status !== 'approved') return say('Only an approved floor plan can be current. Assign it now and make it current once it is approved.', true);
    run(() => state.client.assignPlan(floor.id, floor.version, plan.id, current), `${plan.title || plan.id} is on ${floor.name}.`);
  });
  return [
    form(floorFields(floor), {
      submit: 'Save',
      check: (v) => checkFloor(floorValues(v)),
      send: (v) => state.client.updateFloor(floor.id, floor.version, floorValues(v)),
      done: 'The floor is saved.',
    }),
    h('section', { class: 'detail-section' }, h('h3', { text: 'Floor plans' }),
      h('p', { class: 'hint', text: 'Every plan put on this floor, newest first. People see the current one; only an approved plan can be current.' }),
      revs.length
        ? h('table', { class: 'layer-table plan-table' },
          h('thead', {}, h('tr', {}, ['Plan', 'Status', 'Assigned', ''].map((t) => h('th', { text: t })))), h('tbody', {}, rows))
        : h('p', { class: 'hint', text: 'No floor plans yet.' }),
      h('h4', { text: 'Assign a floor plan' }), assign,
      h('h4', { text: 'Import a floor plan for this floor' }), importer(floor)),
    h('section', { class: 'detail-section' }, h('h3', { text: 'Delete' }), remover(floor, 'floor',
      () => state.client.deleteFloor(floor.id, floor.version),
      floor.plans.length ? `Unassign its ${plural(floor.plans.length, 'floor plan')} first.` : null)),
  ];
}

// importer uploads a drawing through the product API, as the workbench's
// import does, then puts the new plan on the floor. It is traced in the
// background; the floor's list follows its progress.
function importer(floor) {
  const formats = state.info?.formats ?? [];
  const file = h('input', { type: 'file', accept: formats.length ? acceptAttr(formats) : null, 'aria-label': 'Floor plan file' });
  file.addEventListener('change', async () => {
    const chosen = file.files?.[0];
    file.value = '';
    if (!chosen) return;
    const limit = state.info?.maxUploadBytes;
    if (limit && chosen.size > limit) return say(`${chosen.name} is over the ${Math.round(limit / 2 ** 20)} MB upload limit.`, true);
    if (formats.length) {
      const verdict = await checkFile(chosen, formats);
      if (!verdict.ok) return say(verdict.reason, true);
    }
    say(`Uploading ${chosen.name}…`);
    let uploaded;
    try {
      uploaded = await api.upload(chosen);
    } catch (err) {
      return say(`${chosen.name}: ${err.message}`, true);
    }
    const { plan, duplicate } = uploaded;
    const latest = state.index.get(floor.id)?.record ?? floor;
    await run(() => state.client.assignPlan(floor.id, latest.version, plan.id, false), duplicate
      ? `That file was imported before, as ${plan.title}; it is on ${floor.name} now.`
      : `${plan.title} is queued for tracing and on ${floor.name}. Make it current once it is approved.`);
  });
  return h('div', { class: 'importer' }, file,
    formats.length ? h('small', { class: 'hint', text: `Images or drawings: ${formats.map((f) => f.label).join(', ')}.` }) : null);
}

function plansView() {
  const placed = floorsOfPlans(state.index);
  const all = [...state.plans].sort((a, b) => String(b.createdAt ?? '').localeCompare(String(a.createdAt ?? '')));
  const rows = all.map((p) => {
    const floor = placed.get(p.id);
    return h('tr', {},
      h('td', {}, h('a', { href: `./?plan=${encodeURIComponent(p.id)}`, text: p.title || p.id })),
      h('td', {}, statusBadge(p)),
      h('td', {}, floor ? h('a', { href: `#${floor.id}`, text: trail(state.index, floor.id).slice(1).map((n) => n.record.name).join(' › ') })
        : h('span', { class: 'hint', text: 'Unassigned' })));
  });
  return [
    h('header', { class: 'detail-head' }, h('h2', { id: 'detail-title', text: 'Floor plans' }),
      h('p', { class: 'hint', text: 'Every imported plan and the floor it is on. Open a floor to put a plan on it.' })),
    all.length
      ? h('table', { class: 'layer-table plan-table' }, h('thead', {}, h('tr', {}, ['Plan', 'Status', 'Floor'].map((t) => h('th', { text: t })))), h('tbody', {}, rows))
      : h('p', { class: 'hint', text: 'No floor plans have been imported yet.' }),
  ];
}

function plural(n, noun) {
  return n === 1 ? `1 ${noun}` : `${n} ${noun}s`;
}

// ---- start

const saved = sessionStorage.getItem(TOKEN_KEY);
if (saved) unlock(saved);
else lock();
