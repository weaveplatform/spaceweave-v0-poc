// The admin page: the organisation's sites, buildings and floors, the
// floor plans on each floor, and who may sign in and what they may do.
// Changes go to the operator API as the signed-in person; plans are read and
// imported through the product API, as the workbench does. Each section is
// shown only to someone whose policies allow its action somewhere
// (sectionsFor in model.js); the server decides every request, and filters
// every list, on each record's SRN.
//
// The address says what is shown: #overview, #organisation, #plans, an
// access section such as #users, or a place's id, each optionally followed
// by /tab.
import { createApi } from '../api.js';
import { signInUrl } from '../auth/model.js';
import { acceptAttr, checkFile } from '../formats.js';
import { createThemePicker } from '../brand/picker.js';
import { BUILTIN_THEMES } from '../brand/tokens.js';
import { applyIdentity, identityView, loadBrand, themesFor } from '../brand/identity.js';
import { createAdminClient } from './client.js';
import { createDashboard } from './dashboard.js';
import { createAccessLayout } from './access-layout.js';
import { PEOPLE_PAGE_SIZE, readAccessSection, readPeople } from './access-data.js';
import { accessHome, accessLabel, accessSection, drawAdminNav, isAccessSection, isManagedSection, searchAdmin } from './navigation.js';
import { icon } from './icons.js';
import {
  MAX_NAME, MAX_ADDRESS, MIN_ORDINAL, MAX_ORDINAL, STATUS_GROUPS, SITE_STEPS,
  indexPlaces, trail, floorsOfPlans, unassigned, revisions, nextOrdinal, statusGroup, placePath,
  planFacets, filterPlans, checkSiteStep,
  checkOrganisation, checkSite, checkBuilding, checkFloor, siteInput, explain,
  initials, sectionsFor, homeFor, may, detailOf, detailHref, parseRoute, routeHash, candidates, memberCountText, activeMembers, advisorRows, DETAIL_PAGES, policyStarter, checkPolicyName, jsonProblem, prettyPolicy,
  FINDING_TONES, FINDING_LABELS, blocking, OUTCOMES, reasonText, viaText, POLICY_TYPES, POLICY_KINDS, filterPolicies,
  filterActions, servicesOf, checkSimulation, simulationInput, MAX_POLICY_DESCRIPTION, MAX_POLICY_VERSIONS, checkInvite, checkRole, checkToken, tokenInput, checkSettings,
  tokenState, USER_TONES, roleNames, MAX_EMAIL, MAX_ROLE_NAME, MAX_DESCRIPTION, MAX_TOKEN_NAME, MAX_TOKEN_DAYS,
  checkProvider, providerInput, providerState, CALLBACK_PATH, VENDORS, entraTenant, oktaParts, vendorScopes,
  MAX_PROVIDER_NAME, MAX_ISSUER, MAX_CLIENT_ID, MAX_CLIENT_SECRET, MAX_GROUP, MAX_DIRECTORY_KEY,
  eventTypesByArea, eventTypeLabel, patternLabel, authMethodText, changes, valueText, TIME_RANGES, eventFilterProblem, eventQuery,
  actorChoices, subscriptionState, deliveryState, lastAttempt, answerText, checkSubscription, subscriptionInput,
  MAX_SUBSCRIPTION_URL, MAX_SUBSCRIPTION_DESCRIPTION, PREVIOUS_SECRET_HOURS, splitList,
} from './model.js';

const $ = (sel) => document.querySelector(sel);
// A session that ends while the page is open sends the browser to sign in,
// and back here afterwards.
const toSignIn = () => location.assign(signInUrl(location));
let dashboard;
let showingDashboard = false;
let refreshGeneration = 0;
const api = createApi(globalThis.fetch, { onSignedOut: toSignIn });
const WORKING = new Set(['queued', 'converting', 'tracing']);
const KIND_ICON = { site: 'site', building: 'building', floor: 'floor' };

const state = {
  client: null,
  me: null,
  access: { users: null, roles: null, tokens: null, settings: null, mine: null, query: '', status: '', start: 0, groupQuery: '', applicationQuery: '', personalQuery: '', subscriptionQuery: '' },
  // The audit log keeps its filters, the pages loaded so far and which rows
  // are open; the subscriptions pages keep which deliveries are open.
  events: {
    filters: { type: '', actor: '', subject: '', range: 'week', since: '', until: '' },
    items: null, next: null, types: null, open: new Set(), auditUsers: [], auditTokens: [], queryTicket: 0, error: null, loading: false,
    subscriptions: null, subscription: null, deliveries: null, openDeliveries: new Set(),
  },
  iam: {
    policies: null, policy: null, versions: null, entities: null, permissions: null, accessed: null, guardrails: null,
    catalogue: null, simulation: null, filters: { type: '', kind: '', query: '' }, actionFilters: { service: '', level: '', query: '' },
  },
  places: null,
  index: new Map(),
  plans: [],
  plansError: null,
  workbenchLoaded: false,
  info: null,
  route: { id: 'overview', tab: '' },
  filters: { query: new URLSearchParams(location.search).get('q') ?? '', groups: new Set(), placement: new Set(), site: '' },
  navOpen: {},
  sectionRead: null,
  poll: 0,
};

// ---- brand and theme, as on the floor plans page

const themePicker = createThemePicker({ button: $('#appearance-open'), menu: $('#appearance-menu'), themes: BUILTIN_THEMES });
loadBrand().then((brand) => {
  if (!brand) return;
  const view = identityView(brand);
  for (const block of document.querySelectorAll('.admin .brand')) {
    applyIdentity(document, view, block);
    // The identity's tagline describes the product; this page is its admin.
    const tagline = block.querySelector('p');
    tagline.hidden = false;
    tagline.textContent = sectionOrg();
  }
  document.title = `${view.name} · Admin`;
  themePicker.setThemes(themesFor(brand));
});

// ---- DOM helpers

function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'text') el.textContent = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const c of children.flat(Infinity)) if (c != null && c !== false) el.append(c);
  return el;
}

/** A button: kind is primary, danger, ghost-danger or plain; with an icon in front. */
function btn(label, { kind = '', icon: name, onclick, type = 'button', small = false, disabled = false, title } = {}) {
  return h('button', {
    type, onclick, disabled, title,
    class: ['adm-btn', kind && `adm-btn-${kind}`, small && 'adm-btn-sm'].filter(Boolean).join(' '),
  }, name ? icon(name, { size: small ? 14 : 16 }) : null, label);
}

const linkBtn = (label, href, name) => h('a', { class: 'adm-btn', href }, name ? icon(name, { size: 16 }) : null, label);

function card({ title, icon: name, actions = [], cls = '' }, ...body) {
  return h('section', { class: `adm-card ${cls}`.trim() },
    title ? h('header', { class: 'adm-card-head' }, h('h2', {}, name ? icon(name, { size: 18 }) : null, title), actions) : null,
    h('div', { class: 'adm-card-body' }, body));
}

function empty({ icon: name, title, text, actions = [], bare = false }) {
  return h('div', { class: `adm-empty${bare ? ' bare' : ''}` },
    h('span', { class: 'adm-empty-icon' }, icon(name, { size: 26 })),
    h('h3', { text: title }), text ? h('p', { text }) : null,
    actions.length ? h('div', { class: 'adm-actions' }, actions) : null);
}

function statusOf(status) {
  const group = STATUS_GROUPS.find((g) => g.statuses.includes(status));
  const word = status ? status[0].toUpperCase() + status.slice(1) : 'Deleted';
  return { label: group && group.id !== 'working' ? group.label : word, tone: group?.tone ?? '' };
}

function statusBadge(status) {
  const { label, tone } = statusOf(status);
  return h('span', { class: 'adm-badge' }, h('span', { class: `dot ${tone}` }), label);
}

const accessUI = createAccessLayout({ h, btn, empty });

const when = (iso) => (iso ? new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : '');
const plural = (n, noun) => (n === 1 ? `1 ${noun}` : `${n} ${noun}s`);
const planTitle = (p) => p?.title || p?.id || '';
const openPlan = (id) => `./?plan=${encodeURIComponent(id)}`;

// ---- toasts

function toast(message, error = false) {
  if (!message) return;
  const el = h('div', { class: `adm-toast${error ? ' error' : ''}` }, icon(error ? 'info' : 'check', { size: 16 }), h('span', { text: message }));
  $('#toasts').append(el);
  setTimeout(() => el.remove(), error ? 9000 : 4500);
}

// ---- who is signed in

function paintAccount() {
  const { me } = state;
  $('#account-avatar').textContent = initials(me.name || me.email || '');
  $('#account-name').textContent = me.name;
  $('#account-email').textContent = me.email ?? '';
  $('#menu-tokens').hidden = !may(me, 'identity:ListPersonalTokens');
}

$('#sign-out').addEventListener('click', async () => {
  await api.signOut().catch(() => {});
  location.assign('login.html');
});

async function start() {
  try {
    state.me = await api.me();
  } catch (err) {
    // 401 has already sent the browser to sign in.
    if (err.status !== 401) toast(explain(err).message, true);
    return;
  }
  state.client = createAdminClient(globalThis.fetch, { onSignedOut: toSignIn });
  dashboard = createDashboard({
    client: state.client, personId: state.me.id, h, btn, linkFor: dashboardResource, notify: toast,
    collectionHref: (id) => routeHash('overview', id === 'overview' ? '' : id),
  });
  paintAccount();
  $('#shell').hidden = false;
  try {
    await refresh();
  } catch (err) {
    toast(explain(err).message, true);
  }
}

function dashboardResource(kind, id) {
  if (kind === 'plan') return openPlan(id);
  if (KIND_ICON[kind] && state.index.has(id)) return routeHash(id);
  if (['user', 'group', 'policy'].includes(kind) && sectionsFor(state.me).includes(DETAIL_PAGES[kind])) return detailHref(kind, id);
  return null;
}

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
  const generation = ++refreshGeneration;
  const requested = parseRoute(location.hash).id || homeFor(state.me);
  const loadingDashboard = requested === 'overview';
  const loadingAccess = isManagedSection(requested) || requested === 'access' && accessHome(state.me);
  const placing = may(state.me, 'places:ListSites');
  if (loadingDashboard) {
    readRoute();
    render();
    clearTimeout(state.poll);
  }
  if (loadingAccess) {
    readRoute();
    const [places] = await Promise.all([
      placing ? state.client.places().catch(() => state.places) : null,
      loadSection({ showLoading: state.sectionRead?.id !== state.route.id }),
    ]);
    if (generation !== refreshGeneration) return;
    state.places = places;
    state.index = places ? indexPlaces(places) : new Map();
    clearTimeout(state.poll);
    render();
    return;
  }
  const catalogue = placing || may(state.me, 'floorplans:ListFloorPlans');
  const plansRead = catalogue && !loadingDashboard
    ? listPlans().then((plans) => ({ plans })).catch((error) => ({ plans: [], error }))
    : { plans: state.plans, error: state.plansError };
  const [places, result, info] = await Promise.all([
    placing ? state.client.places().catch((err) => { if (loadingDashboard || requested === 'plans') return state.places; throw err; }) : Promise.resolve(null),
    plansRead,
    state.info || loadingDashboard || !(placing || may(state.me, 'floorplans:UploadFloorPlan'))
      ? Promise.resolve(state.info) : api.info().catch(() => null),
  ]);
  if (generation !== refreshGeneration) return;
  state.places = places;
  state.index = places ? indexPlaces(places) : new Map();
  state.plans = result.plans;
  state.plansError = result.error;
  if (!loadingDashboard && !result.error) state.workbenchLoaded = true;
  state.info = info;
  readRoute();
  if (loadingDashboard) {
    renderSidebar();
    return;
  }
  await loadSection({ showLoading: state.sectionRead?.id !== state.route.id });
  if (generation !== refreshGeneration) return;
  render();
  schedulePoll();
}

// A route owns its read result. A late request from another route or a
// previous filter cannot overwrite the visible record.
async function loadSection({ showLoading = false } = {}) {
  const { id, tab } = state.route;
  if (isManagedSection(id)) {
    const read = { id, tab, status: 'loading' };
    state.sectionRead = read;
    if (id === 'users') state.access.peopleTicket = (state.access.peopleTicket ?? 0) + 1;
    if (id === 'audit') state.events.queryTicket += 1;
    if (showLoading) render();
    try {
      const data = await readAccessSection({ id, tab }, {
        client: state.client, api, person: state.me,
        access: { ...state.access }, events: { ...state.events, filters: { ...state.events.filters } },
      });
      if (state.sectionRead !== read || state.route.id !== id || state.route.tab !== tab) return;
      for (const key of ['access', 'iam', 'events']) Object.assign(state[key], data?.[key]);
      if (id === 'users') {
        state.access.peopleBusy = false;
        state.access.peopleError = null;
      }
      if (id === 'audit') {
        state.events.error = null;
        state.events.loading = false;
      }
      read.status = 'ready';
    } catch (err) {
      if (state.sectionRead !== read || state.route.id !== id || state.route.tab !== tab) return;
      read.status = 'error';
      read.error = err;
    }
    return;
  }

  state.sectionRead = null;
  if (id === 'simulator') {
    const optional = (load) => load().catch(() => {});
    await Promise.all([
      optional(async () => { state.access.simulatorUsers = await state.client.users({ count: 200 }); }),
      optional(async () => { state.access.roles = await state.client.groups(); }),
      optional(async () => { state.access.tokens = (await state.client.applicationTokens()).tokens; }),
    ]);
  } else if (id === 'actions') state.iam.catalogue ??= (await api.actions()).actions;
}

async function reloadAccess() {
  await loadSection({ showLoading: true });
  render();
}

function accessReadPage(id) {
  if (!isManagedSection(id)) return null;
  const read = state.sectionRead;
  if (read?.id === id && read.tab === state.route.tab && read.status === 'ready') return null;
  const error = read?.id === id && read.tab === state.route.tab ? read.error : null;
  const heading = error?.status === 403 ? 'Access denied' : error?.status === 404 ? 'Item unavailable' : error ? 'Could not load this page' : 'Loading…';
  return {
    title: accessLabel(id),
    body: [accessUI.status({ heading, loading: !error, text: error ? explain(error).message : null, retry: error ? reloadAccess : null })],
  };
}

// Plans being traced change status on their own; keep the page in step
// while any is, as the floor plans page does.
function schedulePoll() {
  clearTimeout(state.poll);
  const { id } = state.route;
  const workbench = id !== 'overview' && (PLACE_PAGES.has(id) || state.index.has(id));
  if (!state.client || !workbench || !state.plans.some((p) => WORKING.has(p.status))) return;
  state.poll = setTimeout(() => {
    if (document.hidden) return schedulePoll();
    refresh().catch(() => schedulePoll());
  }, 3000);
}

/** run sends one change, reloads, and says how it went; null when it failed. */
async function run(change, done) {
  try {
    const result = await change();
    await refresh();
    toast(typeof done === 'function' ? done(result) : done);
    return result ?? true;
  } catch (err) {
    const { message, signedOut, reload } = explain(err);
    if (signedOut) return null; // already on its way to sign in
    if (reload) await refresh().catch(() => {});
    toast(message, true);
    return null;
  }
}

// ---- routing

const PLACE_PAGES = new Set(['overview', 'organisation', 'plans']);
const ACCESS_PAGES = new Set(['users', 'groups', 'api-tokens', 'policies', 'guardrails', 'simulator', 'sso', 'sign-in', 'audit', 'webhooks', 'tokens', 'actions']);

function readRoute() {
  const { id, tab } = parseRoute(location.hash);
  const allowed = new Set(sectionsFor(state.me));
  const home = homeFor(state.me);
  let target = id === 'access' ? accessHome(state.me) || home : id || home;
  if (state.places && target === state.places.organisation.id) target = 'organisation';
  const detail = detailOf(target);
  const known = detail ? allowed.has(DETAIL_PAGES[detail.kind])
    : (PLACE_PAGES.has(target) || ACCESS_PAGES.has(target)) ? allowed.has(target) : state.index.has(target);
  if (!known) {
    // Gone (just deleted, a stale link, or a section this person can't
    // open): back to where they start.
    target = home;
    history.replaceState(null, '', `#${home}`);
  }
  state.route = { id: target, tab };
}

function go(id, tab = '') {
  const hash = routeHash(id, tab);
  if (location.hash === hash) render();
  else location.hash = hash;
}

window.addEventListener('hashchange', async () => {
  if (!state.client) return;
  if (showingDashboard && ['', 'overview'].includes(parseRoute(location.hash).id)) {
    setSideMenu(false);
    readRoute();
    dashboard.selectCollection(state.route.tab);
    $('#page').scrollTop = 0;
    return;
  }
  setSideMenu(false);
  const previous = state.route.id;
  const hadTabFocus = document.activeElement?.matches('#page-tabs [role="tab"]');
  try {
    const requested = parseRoute(location.hash).id || homeFor(state.me);
    const openingWorkbench = requested === 'plans' || requested === 'organisation' || state.index.has(requested);
    if (showingDashboard || requested === 'overview' || openingWorkbench && !state.workbenchLoaded) {
      await refresh();
    } else {
      const generation = ++refreshGeneration;
      readRoute();
      await loadSection({ showLoading: true });
      if (generation === refreshGeneration) {
        render();
        if (hadTabFocus && state.route.id === previous) $('#page-tabs [aria-selected="true"]')?.focus({ preventScroll: true });
      }
    }
  } catch (err) {
    toast(explain(err).message, true);
  }
  $('#page').scrollTop = 0;
});

// ---- render

const ACCESS_VIEWS = {
  users: () => usersPage(), groups: () => groupsPage(), 'api-tokens': () => appTokensPage(),
  policies: () => policiesPage(), guardrails: () => guardrailsPage(), simulator: () => simulatorPage(), actions: () => actionsPage(),
  sso: () => ssoPage(), 'sign-in': () => signInPage(), audit: () => auditPage(), webhooks: () => webhooksPage(), tokens: () => myTokensPage(),
};

function renderSidebar() {
  const sideOrg = $('#side-org');
  if (sideOrg) sideOrg.textContent = sectionOrg();
  renderNav();
}

function sectionOrg() {
  const name = state.places?.organisation.name;
  return name && name.toLowerCase() !== $('.adm-side .brand h1').textContent.toLowerCase() ? name : 'Administration';
}

function render() {
  if (!state.me) return;
  const { id } = state.route;
  const nextDashboard = id === 'overview';
  document.body.classList.toggle('admin-dashboard', nextDashboard);
  document.body.classList.toggle('admin-access', isManagedSection(id));
  document.body.classList.toggle('admin-floorplans', id === 'plans');
  const rail = $('#access-navigation');
  const inAccess = isAccessSection(id);
  rail.hidden = !inAccess;
  $('#admin-main').classList.toggle('with-access-nav', inAccess);
  const key = inAccess ? accessSection(id) : '';
  if (rail.dataset.active !== key) {
    rail.dataset.active = key;
    rail.replaceChildren(...accessUI.nav(state.me, id, go));
  }
  renderSidebar();
  if (nextDashboard) {
    if (!showingDashboard) {
      showingDashboard = true;
      paint({ title: 'Dashboard', body: [dashboard.element] });
      dashboard.activate(state.route.tab);
    }
    return;
  }
  if (showingDashboard) dashboard.leave();
  showingDashboard = false;
  const detail = detailOf(id);
  const view = id === 'none' ? nothingPage()
    : accessReadPage(id) ?? (detail ? detailPage(detail)
    : ACCESS_VIEWS[id] ? ACCESS_VIEWS[id]()
      : id === 'organisation' && state.places ? organisationPage()
        : id === 'plans' ? plansPage()
          : id === 'organisation' ? nothingPage()
            : { site: sitePage, building: buildingPage, floor: floorPage }[state.index.get(id).kind](state.index.get(id).record));
  // A place's page says its SRN, the name a policy's Resource matches.
  if (view.srn === undefined) view.srn = id === 'organisation' ? state.places?.organisation.srn : state.index.get(id)?.record.srn;
  paint(view);
}

/** paint puts a page description on the page: header, tabs and body. */
function paint({ title, srn, crumbs = [], actions = [], controls, tabs = [], tab, body, split = false }) {
  closeMenu();
  const focus = document.activeElement?.dataset.accessFocus;
  $('#page-title').textContent = title;
  const srnLine = $('#page-srn');
  srnLine.hidden = !srn;
  srnLine.replaceChildren(...(srn ? ['SRN ', h('code', { text: srn })] : []));
  $('#crumbs').hidden = crumbs.length === 0;
  $('#crumbs').replaceChildren(...crumbs.flatMap(([label, href], i) => [
    i ? icon('chevronRight', { size: 12 }) : null, href ? h('a', { href, text: label }) : h('span', { text: label })]).filter(Boolean));
  $('#page-actions').replaceChildren(...actions.filter(Boolean));
  const pageControls = $('#page-controls');
  pageControls.hidden = !controls;
  pageControls.replaceChildren(...(controls ? [controls] : []));
  const strip = $('#page-tabs');
  strip.hidden = tabs.length === 0;
  strip.replaceChildren(...tabs.map(([id, label]) => h('button', {
    type: 'button', role: 'tab', class: 'adm-tab', 'aria-selected': String(id === tab), 'aria-controls': 'page',
    tabindex: id === tab ? 0 : -1,
    onclick: (event) => { event.currentTarget.focus(); go(state.route.id, id); },
  }, label)));
  const page = $('#page');
  page.classList.toggle('split', split);
  if (tabs.length) page.setAttribute('role', 'tabpanel');
  else page.removeAttribute('role');
  page.replaceChildren(...body.filter(Boolean));
  if (focus) [...page.querySelectorAll('[data-access-focus]')].find((el) => el.dataset.accessFocus === focus)?.focus({ preventScroll: true });
}

$('#page-tabs').addEventListener('keydown', (event) => {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
  const tabs = [...event.currentTarget.querySelectorAll('[role="tab"]')];
  const at = tabs.indexOf(document.activeElement);
  if (at < 0) return;
  event.preventDefault();
  const next = event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1
    : (at + (event.key === 'ArrowRight' ? 1 : -1) + tabs.length) % tabs.length;
  tabs[at].tabIndex = -1;
  tabs[next].tabIndex = 0;
  tabs[next].focus();
});

function pickTab(tabs) {
  return tabs.some(([id]) => id === state.route.tab) ? state.route.tab : tabs[0][0];
}

// ---- sidebar

const sideToggle = $('#side-toggle');
$('.adm-skip-link').addEventListener('click', (event) => {
  event.preventDefault();
  $('#page').focus();
});
function setSideMenu(open) {
  $('#shell').dataset.menuOpen = String(open);
  sideToggle.setAttribute('aria-expanded', String(open));
}
sideToggle.prepend(icon('menu', { size: 16 }));
sideToggle.addEventListener('click', () => setSideMenu(sideToggle.getAttribute('aria-expanded') !== 'true'));

function renderNav() {
  drawAdminNav($('#side-nav'), state, { h, icon, createSite: createSiteWizard, may, routeHash });
}

// Search permitted destinations and places, using the same index as the sidebar.
(function adminSearch() {
  const input = $('#place-search');
  const list = $('#search-results');
  $('#search-icon').replaceWith(icon('search', { size: 16 }));
  let results = [];
  let active = 0;
  const close = () => {
    list.hidden = true;
    input.setAttribute('aria-expanded', 'false');
    input.removeAttribute('aria-activedescendant');
  };
  const show = () => {
    const q = input.value;
    results = searchAdmin(state.me, state.index, q);
    active = Math.min(active, Math.max(0, results.length - 1));
    if (!q.trim()) return close();
    list.replaceChildren(...(results.length ? results.map((r, i) => h('li', {
      id: `nav-result-${i}`, role: 'option', 'aria-selected': String(i === active),
      onmousedown: (e) => e.preventDefault(), onclick: () => choose(i),
    }, icon(r.icon, { size: 16 }), h('span', { text: r.name }), h('small', { text: r.path || 'Place' })))
      : [h('li', { class: 'empty', text: 'No destinations match.' })]));
    list.hidden = false;
    input.setAttribute('aria-expanded', 'true');
    if (results.length) {
      input.setAttribute('aria-activedescendant', `nav-result-${active}`);
      if (active > 0) list.children[active].scrollIntoView({ block: 'nearest' });
    } else input.removeAttribute('aria-activedescendant');
  };
  const choose = (i) => {
    const r = results[i];
    if (!r) return;
    input.value = '';
    close();
    setSideMenu(false);
    $('#page').focus({ preventScroll: true });
    go(r.id);
  };
  input.addEventListener('input', () => { active = 0; show(); });
  input.addEventListener('focus', show);
  input.addEventListener('blur', close);
  input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      active = (active + (e.key === 'ArrowDown' ? 1 : -1) + results.length) % Math.max(1, results.length);
      show();
    } else if (e.key === 'Enter') {
      e.preventDefault();
      choose(active);
    } else if (e.key === 'Escape') {
      input.value = '';
      close();
    }
  });
  document.addEventListener('keydown', (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k' && !$('#shell').hidden && !document.querySelector('dialog[open]')) {
      e.preventDefault();
      setSideMenu(true);
      input.focus();
      input.select();
    }
  });
}());

// Menus: a button that opens a panel, closed by a click elsewhere or Escape.
// One menu is open at a time, so one pair of document listeners serves all
// of them however often the page is drawn again.
let openMenu = null;
function closeMenu(restore = false) {
  if (!openMenu) return;
  const { button, panel, home } = openMenu;
  openMenu = null;
  panel.hidden = true;
  button.setAttribute('aria-expanded', 'false');
  if (home) {
    panel.classList.remove('adm-menu-floating');
    if (home.isConnected) home.append(panel);
    else panel.remove();
  }
  if (restore) button.focus({ preventScroll: true });
}
document.addEventListener('click', (e) => { if (openMenu && !openMenu.panel.contains(e.target)) closeMenu(); });
document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape' && openMenu) {
    event.preventDefault();
    closeMenu(true);
  }
});
document.addEventListener('scroll', () => { if (openMenu?.home) closeMenu(); }, true);
window.addEventListener('resize', () => { if (openMenu?.home) closeMenu(); });
function menu(button, panel) {
  button.addEventListener('click', (e) => {
    e.stopPropagation();
    const wasOpen = openMenu?.panel === panel;
    closeMenu();
    if (wasOpen) return;
    const home = panel.classList.contains('adm-menu-down') && isManagedSection(state.route.id) ? panel.parentElement : null;
    panel.hidden = false;
    if (home) {
      const anchor = button.getBoundingClientRect();
      document.body.append(panel);
      panel.classList.add('adm-menu-floating');
      const { width, height } = panel.getBoundingClientRect();
      panel.style.left = `${Math.max(8, anchor.right - width)}px`;
      panel.style.top = `${Math.max(8, anchor.bottom + height + 8 > innerHeight ? anchor.top - height - 4 : anchor.bottom + 4)}px`;
    }
    button.setAttribute('aria-expanded', 'true');
    openMenu = { button, panel, home };
    panel.querySelector('[role="menuitem"]')?.focus({ preventScroll: true });
  });
  panel.addEventListener('keydown', (event) => {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const items = [...panel.querySelectorAll('[role="menuitem"]:not([hidden])')];
    if (!items.length) return;
    event.preventDefault();
    const at = items.indexOf(document.activeElement);
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1
      : (at + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length;
    items[next].focus({ preventScroll: true });
  });
  panel.addEventListener('click', () => closeMenu(!document.querySelector('dialog[open]')));
}
menu($('#account-open'), $('#account-menu'));
for (const el of document.querySelectorAll('[data-icon]')) el.replaceWith(icon(el.dataset.icon, { size: 18 }));

/** A "more" button whose menu holds actions such as Delete. */
function moreMenu(items) {
  if (!items.length) return null;
  const button = h('button', { type: 'button', class: 'adm-btn', 'aria-haspopup': 'true', 'aria-expanded': 'false', 'aria-label': 'More actions', title: 'More actions' }, icon('more', { size: 18 }));
  const panel = h('div', { class: 'adm-menu adm-menu-down', role: 'menu', hidden: true },
    items.map(({ label, onclick, danger, icon: name }) => h('button', { type: 'button', role: 'menuitem', class: danger ? 'adm-menu-danger' : null, onclick },
      name ? icon(name, { size: 16 }) : null, label)));
  menu(button, panel);
  return h('div', { class: 'adm-actions' }, button, panel);
}

// ---- dialogs

function closeDialog() {
  const d = $('#dialog');
  if (d.open) d.close();
  d.className = 'adm-dialog';
  d.removeAttribute('aria-labelledby');
  d.replaceChildren();
}
// The close event comes a task after close(): by then a follow-on dialog,
// such as a new token's secret, may already be open in it, so only an
// emptied-and-still-closed dialog is cleared.
$('#dialog').addEventListener('close', () => { if (!$('#dialog').open) $('#dialog').replaceChildren(); });

/**
 * dialog shows a form: submit is called with its values and returns the
 * problems to show, or nothing once it has been sent and succeeded.
 */
function dialog({ title, body, submit, kind = 'primary', cancel = 'Cancel', onSubmit }) {
  const d = $('#dialog');
  const problems = h('ul', { class: 'adm-problems', role: 'alert' });
  const sending = btn(submit ?? '', { kind, type: 'submit' });
  const form = h('form', { method: 'dialog', novalidate: true },
    h('header', { class: 'adm-dialog-head' }, h('h2', { id: 'admin-dialog-title', text: title }),
      h('button', { type: 'button', class: 'adm-icon-btn', 'aria-label': 'Close', onclick: closeDialog }, icon('close', { size: 18 }))),
    h('div', { class: 'adm-dialog-body' }, body, problems),
    h('footer', { class: 'adm-dialog-foot' }, btn(cancel, { onclick: closeDialog }), submit ? sending : null));
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    sending.disabled = true;
    try {
      const found = await onSubmit(Object.fromEntries(new FormData(form)), form);
      if (Array.isArray(found) && found.length) {
        problems.replaceChildren(...found.map((p) => h('li', { text: p[0].toUpperCase() + p.slice(1) })));
        return;
      }
      if (found !== false) closeDialog();
    } finally {
      sending.disabled = false;
    }
  });
  d.className = isManagedSection(state.route.id) && submit && kind !== 'danger' ? 'adm-dialog access-drawer' : 'adm-dialog';
  d.setAttribute('aria-labelledby', 'admin-dialog-title');
  d.replaceChildren(form);
  // One dialog can lead to the next, such as choosing a provider.
  if (!d.open) d.showModal();
  form.querySelector('input:not([type=hidden]):not([type=radio]), select')?.focus();
  return form;
}

function confirmDelete(record, noun, del, blocked) {
  const parent = state.index.get(record.id)?.parent;
  const back = !parent || parent === state.places.organisation.id ? 'organisation' : parent;
  confirmDialog(record.name, noun, async () => { if (await run(del, `${record.name} is deleted.`)) go(back); }, blocked);
}

/** Asks before something that can't be undone; act runs on yes. */
function confirmDialog(name, noun, act, blocked, text = `The ${noun} is deleted for everyone. This can't be undone.`, verb = 'Delete') {
  const record = { name };
  if (blocked) {
    dialog({ title: `Delete ${record.name}`, body: [h('p', { text: blocked })], cancel: 'Close', onSubmit: () => {} });
    return;
  }
  dialog({
    title: `${verb} ${record.name}?`,
    body: [h('p', { text })],
    submit: `${verb} ${noun}`, kind: 'danger',
    onSubmit: act,
  });
}

// ---- form pieces

const field = (label, control, { hint, optional } = {}) => h('label', { class: 'adm-field' },
  h('span', {}, label, optional ? h('small', { text: '(optional)' }) : null), control, hint ? h('small', { class: 'hint', text: hint }) : null);
const input = (name, value = '', attrs = {}) => h('input', { name, value: value ?? '', type: 'text', autocomplete: 'off', ...attrs });

/** A card holding a form that saves a record, with problems shown above the button. */
function editCard(title, fields, { check, send, done }) {
  const problems = h('ul', { class: 'adm-problems', role: 'alert' });
  const save = btn('Save changes', { kind: 'primary', type: 'submit' });
  const form = h('form', { class: 'adm-card', novalidate: true },
    h('header', { class: 'adm-card-head' }, h('h2', { text: title })),
    h('div', { class: 'adm-card-body adm-form' }, fields, problems),
    h('footer', { class: 'adm-card-foot' }, save));
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const values = Object.fromEntries(new FormData(form));
    const found = check(values);
    problems.replaceChildren(...found.map((p) => h('li', { text: p[0].toUpperCase() + p.slice(1) })));
    if (found.length) return;
    save.disabled = true;
    await run(() => send(values), done);
    save.disabled = false;
  });
  return form;
}

function dangerCard(text, label, onclick) {
  return card({ title: 'Danger zone', cls: 'danger' },
    h('p', { class: 'adm-muted', style: 'margin:0', text }),
    h('div', {}, btn(label, { kind: 'ghost-danger', icon: 'trash', onclick })));
}

function timezones() {
  const list = h('datalist', { id: 'timezones' });
  for (const z of Intl.supportedValuesOf?.('timeZone') ?? []) list.append(h('option', { value: z }));
  return list;
}

function siteFields(site) {
  return [
    field('Name', input('name', site.name, { required: true, maxlength: MAX_NAME, placeholder: 'Headquarters' })),
    field('Timezone', input('timezone', site.timezone, { required: true, list: 'timezones', placeholder: 'Europe/London' }),
      { hint: 'An IANA name, such as Europe/London. Bookings and opening hours use it.' }),
    timezones(),
    field('Address', input('address', site.address, { maxlength: MAX_ADDRESS, placeholder: '1 High Street, London' }), { optional: true }),
    h('div', { class: 'adm-row' },
      field('Latitude', input('latitude', site.latitude, { inputmode: 'decimal', placeholder: '51.5072' }), { optional: true }),
      field('Longitude', input('longitude', site.longitude, { inputmode: 'decimal', placeholder: '-0.1276' }), { optional: true })),
  ];
}

function floorFields(floor) {
  return [
    field('Name', input('name', floor.name, { required: true, maxlength: MAX_NAME, placeholder: 'Level 1' })),
    field('Floor number', input('ordinal', floor.ordinal, { type: 'number', min: MIN_ORDINAL, max: MAX_ORDINAL, step: 1, required: true }),
      { hint: 'Orders the floors: 0 is the ground floor, negative numbers are below it.' }),
  ];
}

const floorValues = (v) => ({ name: v.name.trim(), ordinal: v.ordinal === '' ? NaN : Number(v.ordinal) });
const checkSiteForm = (v) => {
  const s = siteInput(v);
  return checkSite({ ...s, address: s.address ?? '', latitude: s.latitude ?? null, longitude: s.longitude ?? null });
};

// ---- organisation

function organisationPage() {
  const org = state.places.organisation;
  const tabs = [['sites', 'Sites'], ['settings', 'Settings']];
  const tab = pickTab(tabs);
  const sites = state.places.sites ?? [];
  const body = tab === 'settings'
    ? [h('div', { class: 'adm-narrow' }, editCard('Organisation', [
      field('Name', input('name', org.name, { required: true, maxlength: MAX_NAME })),
      field('Region', input('region', org.region, { maxlength: 40, placeholder: 'eu-west' }), { optional: true, hint: 'Where its data is kept: lowercase letters, digits and hyphens.' }),
    ], {
      check: (v) => checkOrganisation({ name: v.name.trim(), region: v.region.trim() }),
      send: (v) => state.client.updateOrganisation(org.version, { name: v.name.trim(), ...(v.region.trim() ? { region: v.region.trim() } : {}) }),
      done: 'The organisation is saved.',
    }))]
    : [card({ title: 'Sites', icon: 'site', actions: [btn('Create site', { icon: 'plus', onclick: createSiteWizard })] }, sites.length
      ? table(['Site', 'Timezone', 'Buildings', 'Floors'], sites.map((s) => {
        const floors = (s.buildings ?? []).reduce((n, b) => n + (b.floors ?? []).length, 0);
        return row(s.id, [named('site', s.name, s.address), s.timezone, num((s.buildings ?? []).length), num(floors)]);
      }))
      : empty({ icon: 'site', title: "You don't have any sites yet", text: 'A site is a campus or address: it holds buildings, and they hold floors.', actions: [btn('Create site', { kind: 'primary', icon: 'plus', onclick: createSiteWizard })] }))];
  return { title: org.name, tabs, tab, body, actions: [btn('Create site', { kind: 'primary', icon: 'plus', onclick: createSiteWizard })] };
}

// ---- tables

function table(heads, rows) {
  return h('table', { class: 'adm-table' },
    h('thead', {}, h('tr', {}, heads.map((t) => h('th', { text: t, class: /^(Buildings|Floors|Floor plans|Revisions)$/.test(t) ? 'num' : null })))),
    h('tbody', {}, rows));
}
const num = (n) => h('span', { class: 'num-cell', text: String(n) });
function row(id, cells, { href = id ? routeHash(id) : null, cls = '' } = {}) {
  return h('tr', { class: [href && 'link', cls].filter(Boolean).join(' '),
    onclick: href ? (e) => { if (!e.target.closest('a,button')) location.assign(href); } : null,
  }, cells.map((c) => h('td', { class: c?.classList?.contains('num-cell') ? 'num' : null }, c)));
}
const named = (kind, name, sub, href) => h('div', { class: 'adm-name' },
  h('span', { class: 'adm-name-icon' }, icon(KIND_ICON[kind] ?? kind, { size: 16 })),
  h('div', {}, href ? h('a', { href, text: name }) : h('strong', { text: name, style: 'font-weight:500' }), sub ? h('span', { class: 'sub', text: sub }) : null));

function crumbsFor(id) {
  return [['Organisation', '#organisation'], ...trail(state.index, id).slice(1, -1).map((n) => [n.record.name, `#${n.record.id}`])];
}

// ---- site

function sitePage(site) {
  const buildings = site.buildings ?? [];
  const tabs = [['buildings', 'Buildings'], ['details', 'Details']];
  const tab = pickTab(tabs);
  const del = () => confirmDelete(site, 'site', () => state.client.deleteSite(site.id, site.version),
    buildings.length ? `${site.name} has ${plural(buildings.length, 'building')}. Delete them first.` : null);
  const body = tab === 'details'
    ? [h('div', { class: 'adm-narrow', style: 'display:grid;gap:20px' },
      editCard('Site details', siteFields(site), {
        check: checkSiteForm,
        send: (v) => state.client.updateSite(site.id, site.version, siteInput(v)),
        done: 'The site is saved.',
      }),
      dangerCard(buildings.length ? `Delete its ${plural(buildings.length, 'building')} before deleting the site.` : 'Deleting the site removes it for everyone.', 'Delete site', del))]
    : [card({ title: 'Buildings', icon: 'building' }, buildings.length
      ? table(['Building', 'Floors', 'With a current plan'], buildings.map((b) => {
        const floors = b.floors ?? [];
        return row(b.id, [named('building', b.name), num(floors.length), `${floors.filter((f) => f.current).length} of ${floors.length}`]);
      }))
      : empty({ icon: 'building', title: 'No buildings yet', text: `Add the buildings at ${site.name}; then add their floors.`, actions: [btn('Add building', { kind: 'primary', icon: 'plus', onclick: () => addBuildingDialog(site) })] }))];
  return {
    title: site.name, crumbs: crumbsFor(site.id), tabs, tab, body,
    actions: [btn('Add building', { kind: 'primary', icon: 'plus', onclick: () => addBuildingDialog(site) }),
      moreMenu([{ label: 'Edit site', icon: 'pencil', onclick: () => go(site.id, 'details') }, { label: 'Delete site', icon: 'trash', danger: true, onclick: del }])],
  };
}

function addBuildingDialog(site) {
  dialog({
    title: 'Add building', submit: 'Add building',
    body: [h('p', { text: `A building at ${site.name}.` }), field('Name', input('name', '', { required: true, maxlength: MAX_NAME, placeholder: 'Tower A' }))],
    onSubmit: async (v) => {
      const found = checkBuilding({ name: v.name.trim() });
      if (found.length) return found;
      const b = await run(() => state.client.createBuilding(site.id, { name: v.name.trim() }), (r) => `${r.name} is added.`);
      if (!b) return false;
      go(b.id);
      return [];
    },
  });
}

// ---- building

function buildingPage(building) {
  const floors = [...(building.floors ?? [])].sort((a, b) => b.ordinal - a.ordinal);
  const tabs = [['floors', 'Floors'], ['details', 'Details']];
  const tab = pickTab(tabs);
  const byId = new Map(state.plans.map((p) => [p.id, p]));
  const del = () => confirmDelete(building, 'building', () => state.client.deleteBuilding(building.id, building.version),
    floors.length ? `${building.name} has ${plural(floors.length, 'floor')}. Delete them first.` : null);
  const body = tab === 'details'
    ? [h('div', { class: 'adm-narrow', style: 'display:grid;gap:20px' },
      editCard('Building details', [field('Name', input('name', building.name, { required: true, maxlength: MAX_NAME }))], {
        check: (v) => checkBuilding({ name: v.name.trim() }),
        send: (v) => state.client.updateBuilding(building.id, building.version, { name: v.name.trim() }),
        done: 'The building is saved.',
      }),
      dangerCard(floors.length ? `Delete its ${plural(floors.length, 'floor')} before deleting the building.` : 'Deleting the building removes it for everyone.', 'Delete building', del))]
    : [card({ title: 'Floors', icon: 'floor' }, floors.length
      ? table(['', 'Floor', 'Current floor plan', 'Floor plans'], floors.map((f) => row(f.id, [
        h('span', { class: 'adm-ordinal', text: String(f.ordinal), title: 'Floor number' }),
        named('floor', f.name),
        f.current ? h('span', { class: 'adm-badge current' }, h('span', { class: 'dot ok' }), planTitle(byId.get(f.current) ?? { id: f.current }))
          : h('span', { class: 'adm-badge' }, h('span', { class: 'dot hollow' }), 'None'),
        num(f.plans.length),
      ])))
      : empty({ icon: 'floor', title: 'No floors yet', text: `Add the floors of ${building.name}, from the lowest up.`, actions: [btn('Add floor', { kind: 'primary', icon: 'plus', onclick: () => addFloorDialog(building) })] }))];
  return {
    title: building.name, crumbs: crumbsFor(building.id), tabs, tab, body,
    actions: [btn('Add floor', { kind: 'primary', icon: 'plus', onclick: () => addFloorDialog(building) }),
      moreMenu([{ label: 'Edit building', icon: 'pencil', onclick: () => go(building.id, 'details') }, { label: 'Delete building', icon: 'trash', danger: true, onclick: del }])],
  };
}

function addFloorDialog(building) {
  dialog({
    title: 'Add floor', submit: 'Add floor',
    body: [h('p', { text: `A floor of ${building.name}.` }), ...floorFields({ name: '', ordinal: nextOrdinal(building) })],
    onSubmit: async (v) => {
      const found = checkFloor(floorValues(v));
      if (found.length) return found;
      const f = await run(() => state.client.createFloor(building.id, floorValues(v)), (r) => `${r.name} is added.`);
      if (!f) return false;
      go(f.id);
      return [];
    },
  });
}

// ---- floor

function floorPage(floor) {
  const tabs = [['plans', 'Floor plans'], ['details', 'Details']];
  const tab = pickTab(tabs);
  const revs = revisions(floor, state.plans);
  const del = () => confirmDelete(floor, 'floor', () => state.client.deleteFloor(floor.id, floor.version),
    floor.plans.length ? `${floor.name} has ${plural(floor.plans.length, 'floor plan')} on it. Unassign them first; the plans themselves are kept.` : null);
  const latest = () => state.index.get(floor.id)?.record ?? floor;
  const makeCurrent = (r) => run(() => state.client.assignPlan(floor.id, latest().version, r.id, true), `${planTitle(r.entry)} is the current floor plan now.`);
  const unassign = (r) => run(() => state.client.unassignPlan(floor.id, latest().version, r.id), 'The plan is off this floor; it is still in Floor plans.');
  const current = revs.find((r) => r.current);
  let body;
  if (tab === 'details') {
    body = [h('div', { class: 'adm-narrow', style: 'display:grid;gap:20px' },
      editCard('Floor details', floorFields(floor), {
        check: (v) => checkFloor(floorValues(v)),
        send: (v) => state.client.updateFloor(floor.id, floor.version, floorValues(v)),
        done: 'The floor is saved.',
      }),
      dangerCard(floor.plans.length ? `Unassign its ${plural(floor.plans.length, 'floor plan')} before deleting the floor.` : 'Deleting the floor removes it for everyone.', 'Delete floor', del))];
  } else if (revs.length === 0) {
    body = [card({}, empty({
      icon: 'plans', title: 'No floor plans on this floor',
      text: 'Import a drawing or image for this floor, or use one already imported. Once a plan is approved, make it current and people will see it.',
      actions: [btn('Add floor plan', { kind: 'primary', icon: 'plus', onclick: () => addPlanDialog(floor) })], bare: true,
    }))];
  } else {
    body = [
      current
        ? card({ title: 'Current floor plan', icon: 'star', actions: [linkBtn('Open', openPlan(current.id), 'external')] },
          h('div', { class: 'adm-tile selected', style: 'gap:10px' },
            h('span', { class: 'adm-tile-label' }, icon('plans', { size: 16 }), h('strong', { text: planTitle(current.entry ?? { id: current.id }) })),
            h('dl', { class: 'adm-facts' },
              h('div', {}, h('dt', { text: 'Status' }), h('dd', {}, statusBadge(current.entry?.status))),
              h('div', {}, h('dt', { text: 'On this floor since' }), h('dd', { text: when(current.assignedAt) })),
              h('div', {}, h('dt', { text: 'Seen by' }), h('dd', { text: 'Everyone browsing floor plans' })))))
        : card({}, empty({ icon: 'info', title: 'No current floor plan', text: 'People browsing floor plans see nothing for this floor yet. Make an approved plan below current.', bare: true })),
      card({ title: 'Revisions', icon: 'floor' }, h('p', { class: 'adm-muted', style: 'margin:0', text: 'Every plan put on this floor, newest first. Only an approved plan can be current.' }),
        table(['Floor plan', 'Status', 'Added', ''], revs.map((r) => h('tr', { class: r.current ? 'current' : '' },
          h('td', {}, named('plans', planTitle(r.entry ?? { id: r.id }), r.current ? 'Current' : r.entry ? null : 'Deleted from the catalogue', r.entry ? openPlan(r.id) : null)),
          h('td', {}, statusBadge(r.entry?.status)),
          h('td', { text: when(r.assignedAt) }),
          h('td', {}, h('div', { class: 'row-actions' },
            r.canBeCurrent ? btn('Make current', { small: true, kind: 'primary', onclick: () => makeCurrent(r) }) : null,
            r.entry ? h('a', { class: 'adm-btn adm-btn-sm', href: openPlan(r.id) }, 'Open') : null,
            btn('Unassign', { small: true, onclick: () => unassign(r), title: 'Take this plan off the floor; the plan is kept' }))))))),
    ];
  }
  return {
    title: floor.name, crumbs: crumbsFor(floor.id), tabs, tab, body,
    actions: [btn('Add floor plan', { kind: 'primary', icon: 'plus', onclick: () => addPlanDialog(floor) }),
      moreMenu([{ label: 'Edit floor', icon: 'pencil', onclick: () => go(floor.id, 'details') }, { label: 'Delete floor', icon: 'trash', danger: true, onclick: del }])],
  };
}

// addPlanDialog puts a plan on a floor: a new file, imported through the
// product API as the workbench's import does and traced in the background,
// or a plan already imported that is on no floor yet.
function addPlanDialog(floor) {
  const loose = floor ? unassigned(state.plans, state.index) : [];
  const formats = state.info?.formats ?? [];
  const choice = (value, title, text, name, disabled) => h('label', { class: 'adm-choice' },
    h('input', { type: 'radio', name: 'source', value, checked: value === (loose.length ? 'existing' : 'file') ? true : null, disabled }),
    h('span', { class: 'adm-name-icon' }, icon(name, { size: 18 })), h('strong', { text: title }), h('small', { text }));
  let chosen = null;
  const fileInput = h('input', { type: 'file', name: 'file', accept: formats.length ? acceptAttr(formats) : null });
  const fileLabel = h('strong', { text: 'Choose a file' });
  const drop = h('label', { class: 'adm-drop' }, icon('upload', { size: 26 }), fileLabel,
    h('span', { text: formats.length ? formats.map((f) => f.label).join(', ') : 'A drawing or image of the floor' }), fileInput);
  const pick = (file) => { chosen = file ?? null; fileLabel.textContent = chosen ? chosen.name : 'Choose a file'; };
  fileInput.addEventListener('change', () => pick(fileInput.files?.[0]));
  drop.addEventListener('dragover', (e) => { e.preventDefault(); drop.classList.add('over'); });
  drop.addEventListener('dragleave', () => drop.classList.remove('over'));
  drop.addEventListener('drop', (e) => { e.preventDefault(); drop.classList.remove('over'); pick(e.dataTransfer.files?.[0]); });
  const select = h('select', { name: 'plan' }, loose.map((p) => h('option', { value: p.id, text: `${planTitle(p)} · ${statusOf(p.status).label}` })));
  const current = h('label', { class: 'adm-check' }, h('input', { type: 'checkbox', name: 'current' }), 'Make it the current floor plan');
  const floorOptions = !floor && may(state.me, 'places:AssignFloorPlan')
    ? [...state.index.values()].filter(({ kind }) => kind === 'floor') : [];
  const placement = floorOptions.length ? field('Floor', h('select', { name: 'floor', class: 'adm-select' },
    h('option', { value: '', text: 'Unassigned' }),
    floorOptions.map(({ record }) => h('option', { value: record.id, text: placePath(state.index, record.id) })))) : null;
  const fileBox = h('div', { class: 'adm-subtle-box' }, drop, placement, h('small', {
    class: 'adm-muted', text: floor ? 'The drawing is traced in the background. Make it current here once it is approved.'
      : 'The drawing is traced in the background and appears in Floor plans.',
  }));
  const existingBox = h('div', { class: 'adm-subtle-box' }, field('Floor plan', select), current);
  const sync = (form) => {
    const source = form.elements.source?.value ?? 'file';
    fileBox.hidden = source !== 'file';
    existingBox.hidden = source !== 'existing';
    const plan = state.plans.find((p) => p.id === select.value);
    const approved = plan?.status === 'approved';
    current.querySelector('input').disabled = !approved;
    if (!approved) current.querySelector('input').checked = false;
    current.title = approved ? '' : 'Only an approved floor plan can be current';
  };
  const form = dialog({
    title: floor ? `Add a floor plan to ${floor.name}` : 'Import floor plan', submit: floor ? 'Add floor plan' : 'Import plan',
    body: [floor ? h('div', { class: 'adm-choices' },
      choice('file', 'Import a file', 'Upload a drawing or image; it is traced into a floor plan.', 'upload', false),
      choice('existing', 'Use an imported plan', loose.length ? `${plural(loose.length, 'plan')} on no floor yet.` : 'Every imported plan is on a floor already.', 'plans', loose.length === 0)) : null,
    fileBox, existingBox],
    onSubmit: async (v) => {
      const latest = state.index.get(floor?.id ?? v.floor)?.record ?? floor;
      if (v.source === 'existing') {
        const plan = state.plans.find((p) => p.id === v.plan);
        if (!plan) return ['choose a floor plan'];
        return (await run(() => state.client.assignPlan(floor.id, latest.version, plan.id, v.current === 'on'), `${planTitle(plan)} is on ${floor.name}.`)) ? [] : false;
      }
      if (!chosen) return ['choose a file to import'];
      const limit = state.info?.maxUploadBytes;
      if (limit && chosen.size > limit) return [`${chosen.name} is over the ${Math.round(limit / 2 ** 20)} MB upload limit`];
      if (formats.length) {
        const verdict = await checkFile(chosen, formats);
        if (!verdict.ok) return [verdict.reason];
      }
      let uploaded;
      try {
        uploaded = await api.upload(chosen);
      } catch (err) {
        return [`${chosen.name}: ${err.message}`];
      }
      const { plan, duplicate } = uploaded;
      return (await run(
        () => latest ? state.client.assignPlan(latest.id, latest.version, plan.id, false) : Promise.resolve(plan),
        duplicate ? `That file was imported before, as ${plan.title}.`
          : `${plan.title} is being traced.`,
      )) ? [] : false;
    },
  });
  form.addEventListener('change', () => sync(form));
  sync(form);
}

// ---- floor plans

function plansPage() {
  const placed = floorsOfPlans(state.index);
  const f = state.filters;
  const shown = filterPlans(state.plans, state.index, f);
  const facets = planFacets(state.plans, state.index);
  const controls = h('div', { class: 'fp-status-tabs', role: 'group', 'aria-label': 'Plan status' },
    [['', 'All plans', state.plans.length], ...STATUS_GROUPS.map(({ id, label }) => [id, label, facets.groups[id]])]
      .map(([id, label, count]) => h('button', {
        type: 'button', 'data-plan-status': id, 'aria-pressed': String(id ? f.groups.has(id) : f.groups.size === 0),
        'aria-label': `${label}, ${plural(count, 'floor plan')}`,
        onclick: () => {
          if (!id) f.groups.clear();
          else if (f.groups.has(id)) f.groups.delete(id);
          else f.groups.add(id);
          render();
          [...document.querySelectorAll('[data-plan-status]')].find((button) => button.dataset.planStatus === id)?.focus();
        },
      }, label, h('span', { text: count }))));
  const search = h('label', { class: 'adm-search-box fp-search' }, icon('search', { size: 16 }),
    h('input', {
      type: 'search', placeholder: 'Search plans by name or place', value: f.query, 'aria-label': 'Search floor plans', 'data-access-focus': 'Search floor plans',
      oninput: (event) => {
        const { value, selectionStart, selectionEnd } = event.target;
        f.query = value;
        render();
        $('.fp-search input')?.setSelectionRange(selectionStart, selectionEnd);
      },
    }));
  const filters = [
    search,
    state.places?.sites.length ? accessUI.select('Site', f.site,
      [['', 'All permitted sites'], ...state.places.sites.map(({ id, name }) => [id, name])],
      (site) => { f.site = site; render(); }) : null,
    state.places ? accessUI.select('Placement', [...f.placement][0] ?? '',
      [['', 'Any placement'], ['assigned', 'On a floor'], ['unassigned', 'Unassigned']],
      (selection) => { f.placement = new Set(selection ? [selection] : []); render(); }) : null,
  ].filter(Boolean);
  const body = shown.length ? table(['Floor plan', 'Status', 'Place', 'Imported', ''], shown.map((p) => {
    const floor = placed.get(p.id);
    return h('tr', {},
      h('td', {}, named('plans', planTitle(p), floor?.current === p.id ? 'Current plan' : null, openPlan(p.id))),
      h('td', {}, statusBadge(p.status)),
      h('td', {}, floor ? h('a', { class: 'fp-link', href: `#${encodeURIComponent(floor.id)}`, text: placePath(state.index, floor.id) })
        : h('span', { class: 'adm-muted', text: state.places ? 'Unassigned' : '—' })),
      h('td', { text: when(p.createdAt) }),
      h('td', {}, h('a', { class: 'fp-link', href: openPlan(p.id), 'aria-label': `Open ${planTitle(p)}` },
        'Open ', icon('chevronRight', { size: 15 }))));
  })) : empty({
    icon: state.plans.length ? 'search' : 'plans',
    title: state.plans.length ? 'No floor plans match' : 'No floor plans yet',
    text: state.plans.length ? 'Try another search or clear a filter.' : null,
    bare: true,
  });
  const canImport = may(state.me, 'floorplans:UploadFloorPlan');
  return {
    title: 'Floor plans', crumbs: [['Workplace']], controls,
    actions: canImport ? [btn('Import plan', { icon: 'plus', kind: 'primary', onclick: () => addPlanDialog() })] : [],
    body: [state.plansError
      ? accessUI.status({ heading: 'Could not load floor plans', text: explain(state.plansError).message, retry: () => refresh() })
      : accessUI.results({ label: 'Floor plan catalogue', filters, count: plural(shown.length, 'floor plan'), body })],
  };
}

// ---- create site, step by step

function createSiteWizard() {
  const draft = { name: '', timezone: Intl.DateTimeFormat().resolvedOptions().timeZone, address: '', latitude: '', longitude: '', buildings: [] };
  let step = 0;
  let reached = 0;
  const d = $('#dialog');
  const problems = h('ul', { class: 'adm-problems', role: 'alert' });

  const collect = (form) => {
    for (const k of ['name', 'timezone', 'address', 'latitude', 'longitude']) if (form.elements[k]) draft[k] = form.elements[k].value;
    const names = [...form.querySelectorAll('input[name="building"]')];
    if (names.length || SITE_STEPS[step].id === 'buildings') draft.buildings = names.map((i) => i.value.trim());
  };
  const stepBody = () => {
    const id = SITE_STEPS[step].id;
    if (id === 'details') {
      return [h('h2', { text: 'Site details' }), h('p', { class: 'lead', text: 'A site is a campus or an address. Its timezone sets the local time for everything at it.' }),
        field('Name', input('name', draft.name, { required: true, maxlength: MAX_NAME, placeholder: 'Headquarters' })),
        field('Timezone', input('timezone', draft.timezone, { required: true, list: 'timezones', placeholder: 'Europe/London' }), { hint: 'An IANA name, such as Europe/London.' }),
        timezones()];
    }
    if (id === 'location') {
      return [h('h2', { text: 'Location' }), h('p', { class: 'lead', text: 'Where the site is, so people can find it. You can add this later.' }),
        field('Address', input('address', draft.address, { maxlength: MAX_ADDRESS, placeholder: '1 High Street, London' }), { optional: true }),
        h('div', { class: 'adm-row' },
          field('Latitude', input('latitude', draft.latitude, { inputmode: 'decimal', placeholder: '51.5072' }), { optional: true }),
          field('Longitude', input('longitude', draft.longitude, { inputmode: 'decimal', placeholder: '-0.1276' }), { optional: true }))];
    }
    if (id === 'buildings') {
      const names = h('div', { class: 'adm-names' });
      const add = (value = '') => {
        const line = h('div', {}, input('building', value, { maxlength: MAX_NAME, placeholder: 'Tower A', 'aria-label': 'Building name' }),
          h('button', { type: 'button', class: 'adm-icon-btn', 'aria-label': 'Remove', onclick: () => line.remove() }, icon('trash', { size: 16 })));
        names.append(line);
        return line;
      };
      (draft.buildings.length ? draft.buildings : ['']).forEach((n) => add(n));
      return [h('h2', { text: 'Buildings' }), h('p', { class: 'lead', text: 'The buildings at the site. You can add their floors next, or add buildings later.' }),
        h('div', { class: 'adm-subtle-box' }, h('strong', { text: 'Building names', style: 'font-weight:500' }), names,
          h('button', { type: 'button', class: 'adm-add-link', onclick: () => add().querySelector('input').focus() }, icon('plus', { size: 16 }), 'Add another building'))];
    }
    const s = siteInput(draft);
    const buildings = draft.buildings.filter(Boolean);
    return [h('h2', { text: 'Summary' }), h('p', { class: 'lead', text: 'Check the site, then create it.' }),
      card({ title: s.name || 'Unnamed site', icon: 'site' }, h('dl', { class: 'adm-facts' },
        h('div', {}, h('dt', { text: 'Timezone' }), h('dd', { text: s.timezone || '—' })),
        h('div', {}, h('dt', { text: 'Address' }), h('dd', { text: s.address || '—' })),
        h('div', {}, h('dt', { text: 'Coordinates' }), h('dd', { text: s.latitude != null ? `${s.latitude}, ${s.longitude}` : '—' })),
        h('div', {}, h('dt', { text: 'Buildings' }), h('dd', { text: buildings.length ? buildings.join(', ') : 'None yet' }))))];
  };
  const paintWizard = () => {
    problems.replaceChildren();
    const last = step === SITE_STEPS.length - 1;
    const form = h('form', { novalidate: true },
      h('header', { class: 'adm-dialog-head' }, h('h2', { text: 'Create site' }),
        h('button', { type: 'button', class: 'adm-icon-btn', 'aria-label': 'Close', onclick: closeDialog }, icon('close', { size: 20 }))),
      h('div', { class: 'adm-wizard' },
        h('nav', { class: 'adm-steps', 'aria-label': 'Steps' }, h('h3', { text: 'Follow the steps' }),
          h('ol', {}, SITE_STEPS.map((s, i) => h('li', {}, h('button', {
            type: 'button', class: i < step ? 'done' : null, 'aria-current': i === step ? 'step' : null, disabled: i > reached,
            onclick: () => { collect(form); step = i; paintWizard(); },
          }, h('span', { class: 'adm-step-n' }, i < step ? icon('check', { size: 14 }) : String(i + 1)), s.label))))),
        h('div', { class: 'adm-wizard-body' }, h('div', {}, stepBody(), problems))),
      h('footer', { class: 'adm-dialog-foot' },
        step > 0 ? btn('Back', { onclick: () => { collect(form); step -= 1; paintWizard(); } }) : null,
        h('span', { class: 'spacer' }),
        btn('Cancel', { onclick: closeDialog }),
        btn(last ? 'Create site' : 'Continue', { kind: 'primary', type: 'submit' })));
    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      collect(form);
      // Blank building lines are left out, not refused.
      const shown = checkSiteStep(SITE_STEPS[step].id, { ...draft, buildings: draft.buildings.filter(Boolean) });
      problems.replaceChildren(...shown.map((p) => h('li', { text: p[0].toUpperCase() + p.slice(1) })));
      if (shown.length) return;
      if (!last) {
        step += 1;
        reached = Math.max(reached, step);
        paintWizard();
        return;
      }
      draft.buildings = draft.buildings.filter(Boolean);
      const names = draft.buildings;
      const made = (r) => (names.length ? `${r.name} is created; adding ${plural(names.length, 'building')}…` : `${r.name} is created.`);
      const site = await run(() => state.client.createSite(siteInput(draft)), made);
      if (!site) return;
      // One toast for the lot: a failure says itself, success is said once.
      let added = 0;
      for (const name of names) {
        // eslint-disable-next-line no-await-in-loop
        if (!(await run(() => state.client.createBuilding(site.id, { name }), ''))) break;
        added += 1;
      }
      if (names.length && added === names.length) toast(`${plural(added, 'building')} added to ${site.name}.`);
      closeDialog();
      go(site.id);
    });
    d.replaceChildren(form);
    form.querySelector('.adm-wizard-body input')?.focus();
  };
  d.className = 'adm-dialog full';
  paintWizard();
  d.showModal();
  // showModal focuses the first control, the close button; start on the name.
  d.querySelector('.adm-wizard-body input')?.focus();
}

// ---- access: people, roles, tokens, sign-in settings and the audit log

const accessAction = (action, label, options) => may(state.me, action) ? btn(label, options) : null;
const matchesAccess = (query, ...values) => values.some((value) => String(value ?? '').toLowerCase().includes(query.toLowerCase()));
const listCount = (shown, total, noun) => shown === total ? `${total} ${noun}` : `${shown} of ${total} ${noun}`;
const accessSearch = (key, label) => accessUI.search(label, state.access[key], (query) => { state.access[key] = query; render(); });

const capitalised = (p) => p[0].toUpperCase() + p.slice(1);
const badge = (label, tone) => h('span', { class: 'adm-badge' }, h('span', { class: `dot ${tone}` }), label);
const chips = (items) => h('div', { class: 'adm-chips' }, items.map((t) => h('span', { class: 'adm-chip', text: t })));

function roleChoices(checked = [], { name = 'roles', legend = 'Groups' } = {}) {
  const visible = state.access.roles?.groups;
  const groups = visible ?? checked.map((id) => ({ id, name: id === 'viewer' ? 'Viewer' : id }));
  return h('fieldset', { class: 'adm-checks' }, h('legend', { text: legend }),
    visible ? null : h('small', { class: 'hint', text: 'The group directory is unavailable. Existing selections are kept.' }),
    groups.map((r) => h('label', { class: 'adm-check' },
      h('input', { type: 'checkbox', name, value: r.id, checked: checked.includes(r.id) ? true : null }),
      h('span', {}, h('strong', { text: r.name, style: 'font-weight:500' }), r.description ? h('small', { text: r.description }) : null))));
}

/**
 * secretDialog shows a secret the server returns once (a token, or an
 * invitation or reset code) with a button to copy it. Closing it is the
 * last chance to see it.
 */
function secretDialog({ title, lead, secret, label, extra = [] }) {
  const field = h('input', { type: 'text', readonly: true, value: secret, class: 'adm-secret', 'aria-label': label, spellcheck: 'false' });
  const copy = btn('Copy', {
    icon: 'copy', onclick: async () => {
      try {
        await navigator.clipboard.writeText(secret);
        toast(`${label} copied.`);
      } catch {
        field.select();
      }
    },
  });
  dialog({
    title, cancel: 'Done',
    body: [h('p', { text: lead }), h('div', { class: 'adm-secret-row' }, field, copy), ...extra,
      h('p', { class: 'adm-muted', text: "It won't be shown again." })],
    onSubmit: () => {},
  });
  field.select();
}

// People

async function filterPeople(change) {
  const a = state.access;
  const route = state.route;
  const ticket = a.peopleTicket = (a.peopleTicket ?? 0) + 1;
  Object.assign(a, change);
  a.peopleBusy = true;
  a.peopleError = null;
  render();
  try {
    const next = await readPeople(state.client, a);
    if (state.route === route && a.peopleTicket === ticket) Object.assign(a, next);
  } catch (err) {
    if (state.route === route && a.peopleTicket === ticket) a.peopleError = err;
  } finally {
    if (state.route === route && a.peopleTicket === ticket) {
      a.peopleBusy = false;
      render();
    }
  }
}

function usersPage() {
  const a = state.access;
  const page = a.users ?? { users: [], total: 0 };
  const roles = a.roles?.groups ?? [];
  const filtered = Boolean(a.query || a.status);
  const filters = [
    accessUI.search('Search people', a.query, (query) => filterPeople({ query, start: 0 }), 'Search by name or email'),
    accessUI.select('Status', a.status, [['', 'All statuses'], ['active', 'Active'], ['invited', 'Invited'], ['disabled', 'Disabled']],
      (status) => filterPeople({ status, start: 0 })),
  ];
  const self = (u) => u.id === state.me.id;
  const editable = may(state.me, 'identity:UpdateUser');
  const actions = (u) => moreMenu([
    editable && a.roles && { label: 'Change groups', icon: 'shield', onclick: () => userRolesDialog(u) },
    may(state.me, 'identity:ResetUserPassword') && u.status !== 'invited' && { label: 'Reset password', icon: 'lock', onclick: () => resetDialog(u) },
    editable && (u.status === 'disabled'
      ? { label: 'Enable', icon: 'check', onclick: () => run(() => state.client.updateUser(u.id, u.version, { status: 'active' }), `${u.name} can sign in again.`) }
      : !self(u) && { label: 'Disable', icon: 'close', danger: true, onclick: () => confirmDialog(u.name, 'person', () => run(() => state.client.updateUser(u.id, u.version, { status: 'disabled' }), `${u.name} can't sign in now.`), null, `${u.name} is signed out everywhere and can't sign in until enabled again. Their tokens stop working.`, 'Disable') }),
  ].filter(Boolean));
  const personName = (u) => {
    const name = u.name + (self(u) ? ' (you)' : '');
    return may(state.me, 'identity:GetUser') ? h('a', { href: detailHref('user', u.id), text: name }) : h('strong', { text: name });
  };
  const list = page.users.length
    ? table(['Person', 'Groups', 'Status', 'Last signed in', ''], page.users.map((u) => h('tr', {},
      h('td', {}, h('div', { class: 'adm-name' }, h('span', { class: 'adm-avatar sm', 'aria-hidden': 'true', text: initials(u.name || u.email) }),
        h('div', {}, personName(u), h('span', { class: 'sub', text: u.email })))),
      h('td', {}, groupLinks(u.roles, roles)),
      h('td', {}, badge(capitalised(u.status), USER_TONES[u.status] ?? '')),
      h('td', { text: u.lastSignInAt ? when(u.lastSignInAt) : 'Never' }),
      h('td', {}, h('div', { class: 'row-actions' }, actions(u))))))
    : empty({ icon: 'users', title: filtered ? 'No people match' : 'No people yet',
      text: filtered ? 'Try another name or clear the status filter.' : 'Invite someone to give them access to Spaceweave.', bare: true });
  const count = !a.peopleBusy && !a.peopleError && (page.total
    ? `${a.start + 1}–${a.start + page.users.length} of ${page.total} people` : '0 people');
  const pager = !a.peopleBusy && !a.peopleError && page.total > PEOPLE_PAGE_SIZE ? [
    btn('Previous', { disabled: a.start === 0, onclick: () => filterPeople({ start: a.start - PEOPLE_PAGE_SIZE }) }),
    btn('Next', { disabled: a.start + page.users.length >= page.total, onclick: () => filterPeople({ start: a.start + PEOPLE_PAGE_SIZE }) }),
  ] : null;
  const body = a.peopleBusy ? accessUI.status({ heading: 'Loading people…', loading: true })
    : a.peopleError ? accessUI.status({ heading: 'Could not load people', text: explain(a.peopleError).message, retry: () => filterPeople({}) })
      : list;
  return {
    title: 'People', actions: [accessAction('identity:CreateUser', 'Invite person', { kind: 'primary', icon: 'plus', onclick: inviteDialog })],
    body: [accessUI.results({ label: 'People', filters, count, pager, body })],
  };
}

/** groupLinks lists group ids as links to each group's page, by name. */
function groupLinks(ids, roles) {
  if (!ids?.length) return 'None';
  return h('span', { class: 'adm-links' }, ids.flatMap((g, i) => [i ? ', ' : null,
    may(state.me, 'identity:ListGroups') && may(state.me, 'identity:GetGroup')
      ? h('a', { href: detailHref('group', g), text: roleNames([g], roles)[0] ?? g })
      : h('span', { text: roleNames([g], roles)[0] ?? g })]).filter(Boolean));
}

function inviteDialog() {
  dialog({
    title: 'Invite person', submit: 'Invite',
    body: [h('p', { text: 'They get a code to choose a password with. It works for 72 hours.' }),
      field('Name', input('name', '', { required: true, maxlength: MAX_NAME, autocomplete: 'off' })),
      field('Email', input('email', '', { type: 'email', required: true, maxlength: MAX_EMAIL })),
      roleChoices(['viewer'])],
    onSubmit: async (v, form) => {
      const roles = new FormData(form).getAll('roles');
      const found = checkInvite({ ...v, roles });
      if (found.length) return found;
      const made = await run(() => state.client.inviteUser({ name: v.name.trim(), email: v.email.trim(), roles }), (r) => `${r.user.name} is invited.`);
      if (!made) return false;
      setTimeout(() => codeDialog(made.user, made.invitation, 'invitation'));
      return [];
    },
  });
}

/** Shows an invitation or reset code, and the link that fills it in. */
function codeDialog(user, code, what) {
  const link = `${location.origin}/accept.html#code=${encodeURIComponent(code.code)}`;
  secretDialog({
    title: what === 'invitation' ? `Invitation for ${user.name}` : `Password reset for ${user.name}`,
    lead: `Send ${user.email} this link, or the code on its own to enter at ${location.origin}/accept.html. It works until ${when(code.expiresAt)}.`,
    secret: link, label: 'Link',
    extra: [h('p', { class: 'adm-muted' }, 'Code: ', h('code', { text: code.code }))],
  });
}

function resetDialog(u) {
  dialog({
    title: `Reset ${u.name}'s password?`, submit: 'Make a reset code',
    body: [h('p', { text: 'You get a one-time code that lets them choose a new password. It works for an hour. Their current password keeps working until they use it.' })],
    onSubmit: async () => {
      const code = await run(() => state.client.resetPassword(u.id), '');
      if (!code) return false;
      setTimeout(() => codeDialog(u, code, 'reset'));
      return [];
    },
  });
}

function userRolesDialog(u) {
  dialog({
    title: `${u.name}'s groups`, submit: 'Save groups',
    body: [roleChoices(u.roles)],
    onSubmit: async (_, form) => {
      const roles = new FormData(form).getAll('roles');
      if (!roles.length) return ['choose at least one group; disable the person to stop them signing in'];
      return (await run(() => state.client.updateUser(u.id, u.version, { roles }), `${u.name}'s groups are saved.`)) ? [] : false;
    },
  });
}

// User groups

function groupsPage() {
  const all = state.access.roles?.groups ?? [];
  const query = state.access.groupQuery;
  const list = all.filter((group) => matchesAccess(query, group.name, group.description));
  const rows = list.length ? table(['Group', 'Description', 'Members', 'Policies'], list.map((group) => h('tr', {},
    h('td', {}, h('div', { class: 'access-row-title' },
      may(state.me, 'identity:GetGroup') ? h('a', { href: detailHref('group', group.id), text: group.name }) : h('strong', { text: group.name }),
      group.builtIn ? badge('Built-in', 'info') : null)),
    h('td', { text: group.description || '—' }), h('td', { text: memberCountText(group.memberCount) }),
    h('td', {}, group.policies?.length ? chips(group.policies) : 'None'))))
    : empty({ icon: 'users', title: query ? 'No groups match' : 'No groups yet', bare: true });
  return {
    title: 'User groups',
    actions: [accessAction('identity:CreateGroup', 'Create group', { kind: 'primary', icon: 'plus', onclick: () => roleDialog() })],
    body: [accessUI.results({ label: 'User groups', filters: [accessSearch('groupQuery', 'Search groups')],
      count: listCount(list.length, all.length, 'groups'), body: rows })],
  };
}

/** roleDialog creates a group, then opens it, or renames one. */
function roleDialog(role) {
  const others = (state.access.roles?.groups ?? []).filter((r) => r.id !== role?.id);
  dialog({
    title: role ? `Rename ${role.name}` : 'Create group', submit: role ? 'Save' : 'Create group',
    body: [role ? null : h('p', { text: 'You can add people and attach policies once it is made.' }),
      field('Name', input('name', role?.name ?? '', { required: true, maxlength: MAX_ROLE_NAME, placeholder: 'Facilities' })),
      field('Description', input('description', role?.description ?? '', { maxlength: MAX_DESCRIPTION, placeholder: 'Runs the London offices' }), { optional: true })],
    onSubmit: async (v) => {
      const found = checkRole(v, others);
      if (found.length) return found;
      const body = { name: v.name.trim(), ...(v.description.trim() ? { description: v.description.trim() } : {}) };
      const done = await run(() => (role ? state.client.updateGroup(role.id, role.version, body) : state.client.createGroup(body)), `${body.name} is saved.`);
      if (done && !role) go(`group/${done.id}`);
      return done ? [] : false;
    },
  });
}

// Tokens: an application's (API tokens) and the signed-in person's own.

function tokenTable(tokens, revoke, { application = false } = {}) {
  return table(['Token', 'Created', 'Last used', 'Expires', ''], tokens.map((t) => {
    const st = tokenState(t);
    return h('tr', {},
      h('td', {}, h('div', { class: 'adm-name' }, h('span', { class: 'adm-name-icon' }, icon('key', { size: 16 })),
        h('div', {}, application && may(state.me, 'identity:ListPrincipalPolicies') ? h('a', { href: detailHref('token', t.id), text: t.name }) : h('strong', { text: t.name, style: 'font-weight:500' }), h('span', { class: 'sub' }, h('code', { text: `${t.hint}…` }))))),
      h('td', {}, when(t.createdAt)),
      h('td', {}, t.lastUsedAt ? when(t.lastUsedAt) : badge(st.label, st.tone)),
      h('td', {}, t.expiresAt ? (st.label === 'Expired' ? badge('Expired', 'bad') : when(t.expiresAt)) : 'Never'),
      h('td', {}, h('div', { class: 'row-actions' }, accessAction(application ? 'identity:RevokeApplicationToken' : 'identity:RevokePersonalToken',
        'Revoke', { small: true, kind: 'ghost-danger', onclick: () => revoke(t) }))));
  }));
}

function tokenDialog({ title, lead, application, create }) {
  dialog({
    title, submit: 'Create token',
    body: [h('p', { text: lead }),
      field('Name', input('name', '', { required: true, maxlength: MAX_TOKEN_NAME, placeholder: application ? 'Nightly import' : 'My laptop' }), { hint: 'What it is for, so you know which to revoke.' }),
      field('Expires after (days)', input('days', '90', { type: 'number', min: 1, max: MAX_TOKEN_DAYS, step: 1 }), { optional: true, hint: 'Leave it blank for a token that works until it is revoked.' })],
    onSubmit: async (v) => {
      const found = checkToken(v);
      if (found.length) return found;
      const issued = await run(() => create(tokenInput(v)), (r) => `${r.token.name} is created.`);
      if (!issued) return false;
      setTimeout(() => secretDialog({
        title: `${issued.token.name} is ready`, label: 'Token', secret: issued.secret,
        lead: application ? 'Give it to the tool as a bearer token: Authorization: Bearer <token>.' : 'Paste it into spaceweavectl login, or send it as Authorization: Bearer <token>.',
      }));
      return [];
    },
  });
}

function revokeToken(t, revoke) {
  confirmDialog(t.name, 'token', () => run(() => revoke(t.id), `${t.name} is revoked.`), null, 'Anything using it stops working at once. This can\'t be undone.', 'Revoke');
}

function appTokensPage() { return tokensPage(true); }
function myTokensPage() { return tokensPage(false); }

function tokensPage(application) {
  const all = (application ? state.access.tokens : state.access.mine) ?? [];
  const key = application ? 'applicationQuery' : 'personalQuery';
  const query = state.access[key];
  const list = all.filter((token) => matchesAccess(query, token.name, token.hint));
  const kind = application ? 'application' : 'personal';
  const title = application ? 'Application tokens' : 'Personal tokens';
  const create = () => tokenDialog({
    title: `New ${kind} token`,
    application,
    create: (body) => application ? state.client.createApplicationToken(body) : api.createMyToken(body),
    lead: application
      ? 'An application token acts as itself. Attach policies to give it access.'
      : 'A personal token acts as you and uses your current permissions.',
  });
  const action = application ? 'identity:CreateApplicationToken' : 'identity:CreatePersonalToken';
  const revoke = (token) => revokeToken(token, (id) => application ? state.client.revokeApplicationToken(id) : api.revokeMyToken(id));
  return {
    title,
    actions: [accessAction(action, `New ${kind} token`, { kind: 'primary', icon: 'plus', onclick: create })],
    body: [accessUI.results({
      label: title, filters: [accessSearch(key, 'Search tokens')], count: listCount(list.length, all.length, 'tokens'),
      body: list.length ? tokenTable(list, revoke, { application }) : empty({
        icon: 'key', title: query ? 'No tokens match' : `No ${kind} tokens`,
        text: query ? 'Try another name.' : application ? 'Issue a token for a script or integration.' : 'Issue a token for your own tools.', bare: true,
      }),
    })],
  };
}

// Single sign-on

/** A read-only value with a button that copies it. */
function copyRow(value, label) {
  const shown = h('input', { type: 'text', readonly: true, value, class: 'adm-secret', 'aria-label': label, spellcheck: 'false' });
  return h('div', { class: 'adm-secret-row' }, shown, btn('Copy', {
    icon: 'copy', onclick: async () => {
      try {
        await navigator.clipboard.writeText(value);
        toast(`${label} copied.`);
      } catch {
        shown.select();
      }
    },
  }));
}

/** A provider as the API takes it back, with changes. */
const asInput = (p, change = {}) => ({
  vendor: p.vendor, name: p.name, issuer: p.issuer, clientId: p.clientId, scopes: p.scopes, claims: p.claims, domains: p.domains,
  createUsers: p.createUsers, linkByEmail: p.linkByEmail, defaultRoles: p.defaultRoles, groupRoles: p.groupRoles,
  googleGroups: p.googleGroups, enabled: p.enabled, ...change,
});

async function checkConnection(p) {
  try {
    const c = await state.client.checkProvider(p.id);
    toast(c.ok ? `${p.name} answered, and its settings check out.` : `${p.name}: ${c.problems[0]}`, !c.ok);
  } catch (err) {
    toast(explain(err).message, true);
  }
}

const redirectURI = () => `${location.origin}${CALLBACK_PATH}`;

/** Entra takes plain HTTP only for localhost, and refuses 127.0.0.1. */
const loopbackIP = () => /^(127\.|\[::1\])/.test(location.hostname);

function ssoPage() {
  const list = state.access.providers ?? [];
  const roles = state.access.roles?.groups ?? [];
  const add = accessAction('identity:CreateIdentityProvider', 'Add provider', { kind: 'primary', icon: 'plus', onclick: () => vendorPicker() });
  const yes = (b) => (b ? 'Yes' : 'No');
  const cards = list.map((p) => {
    const st = providerState(p);
    const google = p.vendor === 'google';
    return card({
      title: p.name, icon: 'signIn',
      actions: [badge(st.label, st.tone), moreMenu([
        may(state.me, 'identity:UpdateIdentityProvider') && { label: 'Edit', icon: 'pencil', onclick: () => providerDialog(p) },
        may(state.me, 'identity:CheckIdentityProvider') && { label: 'Check connection', icon: 'check', onclick: () => checkConnection(p) },
        may(state.me, 'identity:UpdateIdentityProvider') && {
          label: p.enabled ? 'Turn off' : 'Turn on', icon: 'signIn',
          onclick: () => run(() => state.client.updateProvider(p.id, p.version, asInput(p, { enabled: !p.enabled })),
            `${p.name} is ${p.enabled ? 'off' : 'on'}.`),
        },
        may(state.me, 'identity:DeleteIdentityProvider') && {
          label: 'Remove', icon: 'trash', danger: true,
          onclick: () => confirmDialog(p.name, 'provider', () => run(() => state.client.deleteProvider(p.id, p.version), `${p.name} is removed.`),
            null, 'People who signed in through it keep their accounts, but can\'t sign in this way again. This can\'t be undone.', 'Remove'),
        },
      ])],
    }, h('dl', { class: 'adm-provider-meta' },
      h('dt', { text: 'Provider' }), h('dd', { text: (VENDORS[p.vendor] ?? VENDORS.oidc).label }),
      h('dt', { text: 'Issuer' }), h('dd', {}, h('code', { text: p.issuer })),
      h('dt', { text: 'Client ID' }), h('dd', {}, h('code', { text: p.clientId })),
      h('dt', { text: 'Client secret' }), h('dd', { text: p.secretSet ? 'Stored' : 'None (public client)' }),
      h('dt', { text: 'New people' }), h('dd', { text: p.createUsers ? 'Get an account when they first sign in' : 'Must be invited first' }),
      h('dt', { text: 'Match by email' }), h('dd', { text: yes(p.linkByEmail) }),
      h('dt', { text: google ? 'Workspace domains' : 'Email domains' }), h('dd', { text: p.domains.length ? p.domains.join(', ') : 'Any' }),
      h('dt', { text: 'Everyone gets' }), h('dd', {}, p.defaultRoles.length ? chips(roleNames(p.defaultRoles, roles)) : 'No role'),
      google ? [h('dt', { text: 'Google groups' }), h('dd', {
        text: !p.googleGroups ? 'Not read' : p.directoryKeySet ? 'Read with the stored service account key' : 'Read with the server\'s Google credentials',
      })] : null,
      h('dt', { text: 'By group' }), h('dd', { text: p.groupRoles.length
        ? p.groupRoles.map((g) => `${g.group} → ${roleNames([g.role], roles)[0]}`).join('; ') : 'None' })));
  });
  return {
    title: 'Single sign-on', actions: [add],
    body: [card({ title: 'Redirect URI', icon: 'info' },
      h('p', { class: 'adm-muted', text: 'Register this URI with your identity provider.' }),
      copyRow(redirectURI(), 'Redirect URI'),
      loopbackIP() ? h('p', { class: 'adm-muted', text: `For Microsoft Entra ID, open this page at http://localhost:${location.port || '80'} to copy the redirect URI.` }) : null),
      ...cards,
      !cards.length ? accessUI.results({ label: 'Identity providers', body: empty({
        icon: 'signIn', title: 'No identity providers', bare: true,
        text: 'Add your organisation’s identity provider to let people sign in with their work account.',
      }) }) : null],
  };
}

/** Asks which identity provider to set up, then opens its form. */
function vendorPicker() {
  dialog({
    title: 'Add single sign-on', cancel: 'Cancel',
    body: [h('p', { class: 'adm-muted', style: 'margin-top:0', text: 'Which identity provider does your organisation use?' }),
      h('div', { class: 'adm-vendors' }, Object.entries(VENDORS).map(([id, v]) => h('button', {
        type: 'button', class: 'adm-vendor', 'data-vendor': id, onclick: () => providerDialog(null, id),
      }, h('span', { class: 'adm-vendor-mark', 'aria-hidden': 'true', text: id === 'oidc' ? '' : v.label[0] }, id === 'oidc' ? icon('signIn', { size: 18 }) : null),
      h('span', { class: 'adm-vendor-text' }, h('strong', { text: v.label }), h('small', { text: v.blurb })),
      icon('chevronRight', { size: 16 }))))],
    onSubmit: () => {},
  });
}

/** How to register this server with each provider, step by step. */
const SETUP = {
  entra: [
    'In the Microsoft Entra admin center, open App registrations and choose New registration. For supported account types, choose this organizational directory only.',
    'Under Redirect URI, choose Web and paste the redirect URI below.',
    'From the app\'s Overview, copy the Application (client) ID and the Directory (tenant) ID.',
    'Under Certificates & secrets, add a client secret and copy its Value.',
    'For roles by group: under Token configuration, add a groups claim for Security groups. To choose who may sign in, set Assignment required under Enterprise applications.',
  ],
  google: [
    'In the Google Cloud console, under Google Auth Platform (or APIs & Services), set the OAuth consent screen\'s audience to Internal, so only your organisation can sign in.',
    'Under Clients (or Credentials), create an OAuth client ID for a Web application, and add the redirect URI below to its Authorised redirect URIs.',
    'Copy the client ID and client secret.',
    'For roles by group: enable the Cloud Identity API, and create a service account with a JSON key (on Google Cloud, the server\'s own service account will do). In the Google Admin console, under Account, Admin roles, give the service account the Groups Admin role.',
  ],
  okta: [
    'In the Okta Admin Console, open Applications and choose Create App Integration: OIDC - OpenID Connect, then Web Application.',
    'Add the redirect URI below as a Sign-in redirect URI, and keep the Authorization Code grant.',
    'Under Assignments, choose who may sign in.',
    'From the General tab, copy the Client ID and Client secret.',
    'For roles by group: on the Sign On tab, edit the OpenID Connect ID Token and set the Groups claim filter to groups, Matches regex, .* (for the org authorization server).',
  ],
  oidc: [
    'Register a web application with your provider, using the authorization code flow.',
    'Add the redirect URI below as its redirect URI.',
    'Copy its issuer URL, client ID and client secret.',
    'For roles by group, have the provider put a groups claim in the ID token.',
  ],
};

/** What each provider calls its groups, for the mapping section. */
const GROUP_HINTS = {
  entra: 'Use each security group\'s Object ID, as Entra puts IDs in the groups claim. Roles are worked out again at every sign-in.',
  google: 'Use each Google group\'s email address. Needs Read groups from Google, above. Roles are worked out again at every sign-in.',
  okta: 'Use each Okta group\'s name, as the groups claim carries names. Roles are worked out again at every sign-in.',
  oidc: 'Use each group as the provider names it in the groups claim. Roles are worked out again at every sign-in.',
};

/** One group-to-role row of the provider form. */
function mappingRow(group = '', role = '', placeholder = 'Group') {
  const roles = [...(state.access.roles?.groups ?? [])];
  if (role && !roles.some((candidate) => candidate.id === role)) roles.push({ id: role, name: role });
  const row = h('div', { class: 'adm-mapping' },
    h('input', { name: 'groups', value: group, type: 'text', autocomplete: 'off', placeholder, 'aria-label': 'Group', maxlength: MAX_GROUP }),
    h('select', { name: 'groupRoles', class: 'adm-select', 'aria-label': 'Role' },
      h('option', { value: '', text: 'Choose a role' }),
      roles.map((r) => h('option', { value: r.id, text: r.name, selected: r.id === role ? true : null }))),
    h('button', { type: 'button', class: 'adm-icon-btn', 'aria-label': 'Remove mapping', onclick: () => row.remove() }, icon('close', { size: 16 })));
  return row;
}

const checkbox = (name, on, label, hint) => h('label', { class: 'adm-check' },
  h('input', { type: 'checkbox', name, checked: on ? true : null }),
  h('span', {}, label, hint ? h('small', { class: 'hint', text: hint }) : null));

/** Where the issuer comes from, as each provider's form asks for it. */
function issuerFields(vendor, p) {
  switch (vendor) {
    case 'entra':
      return field('Directory (tenant) ID', input('tenant', entraTenant(p?.issuer), { required: true, spellcheck: 'false', placeholder: '72f988bf-86f1-41af-91ab-2d7cd011db47' }),
        { hint: 'From the app registration\'s Overview.' });
    case 'okta': {
      const parts = oktaParts(p?.issuer);
      return h('div', { class: 'adm-row' },
        field('Okta domain', input('oktaDomain', parts.domain, { required: true, spellcheck: 'false', placeholder: 'example.okta.com' })),
        field('Authorization server', input('oktaServer', parts.server, { spellcheck: 'false', placeholder: 'default' }),
          { optional: true, hint: 'Blank for the org authorization server.' }));
    }
    case 'google':
      return null;
    default:
      return field('Issuer URL', input('issuer', p?.issuer ?? '', { required: true, maxlength: MAX_ISSUER, placeholder: 'https://idp.example.com', spellcheck: 'false' }),
        { hint: 'Its discovery document is at this URL followed by /.well-known/openid-configuration.' });
  }
}

/** Reading groups from Google's directory, which only a Google provider does. */
function googleFields(p) {
  const key = h('textarea', {
    name: 'directoryKey', rows: 4, spellcheck: 'false', class: 'adm-textarea', maxlength: MAX_DIRECTORY_KEY,
    placeholder: p?.directoryKeySet ? 'Stored; leave blank to keep it' : '{"type": "service_account", ...}', 'aria-label': 'Service account key',
  });
  const file = h('input', {
    type: 'file', accept: 'application/json,.json', class: 'adm-file',
    onchange: async (e) => { key.value = await e.target.files[0]?.text() ?? key.value; },
  });
  return h('fieldset', { class: 'adm-checks' }, h('legend', { text: 'Google groups' }),
    checkbox('googleGroups', p?.googleGroups, 'Read groups from Google',
      'Google\'s sign-in carries no groups, so they are read from its Cloud Identity API at each sign-in. Only groups someone is directly in count.'),
    field('Service account key', key, {
      optional: true,
      hint: 'The JSON key file of a service account with the Groups Admin role. Leave blank when this server runs on Google Cloud with its own service account. It is never shown again.',
    }),
    h('label', { class: 'adm-file-row' }, h('span', { class: 'adm-muted', text: 'Or load the file: ' }), file));
}

function providerDialog(p, chosen) {
  const vendor = p?.vendor ?? chosen ?? 'oidc';
  const about = VENDORS[vendor] ?? VENDORS.oidc;
  const others = (state.access.providers ?? []).filter((o) => o.id !== p?.id);
  const rows = h('div', { class: 'adm-mappings' }, (p?.groupRoles ?? []).map((g) => mappingRow(g.group, g.role, about.group)));
  const claims = p?.claims ?? {};
  const google = vendor === 'google';
  dialog({
    title: p ? `Edit ${p.name}` : `Add ${about.label}`, submit: p ? 'Save provider' : 'Add provider',
    body: [
      h('input', { type: 'hidden', name: 'vendor', value: vendor }),
      h('details', { class: 'adm-setup', open: p ? null : true }, h('summary', { text: `Setting it up in ${vendor === 'oidc' ? 'your provider' : about.label}` }),
        h('ol', {}, SETUP[vendor].map((step) => h('li', { text: step }))),
        copyRow(redirectURI(), 'Redirect URI'),
        vendor === 'entra' && loopbackIP() ? h('small', { class: 'hint', text: `Entra won't take this address: open the admin page at http://localhost:${location.port || '80'} to copy one it will.` }) : null),
      field('Name', input('name', p?.name ?? about.name, { required: true, maxlength: MAX_PROVIDER_NAME }), { hint: 'The button says "Sign in with" this name.' }),
      issuerFields(vendor, p),
      field('Client ID', input('clientId', p?.clientId ?? '', { required: true, maxlength: MAX_CLIENT_ID, spellcheck: 'false' })),
      field('Client secret', input('clientSecret', '', {
        type: 'password', autocomplete: 'new-password', maxlength: MAX_CLIENT_SECRET,
        placeholder: p?.secretSet ? 'Stored; leave blank to keep it' : '',
      }), { optional: Boolean(p?.secretSet), hint: 'It is never shown again.' }),
      h('fieldset', { class: 'adm-checks' }, h('legend', { text: 'Who can sign in' }),
        checkbox('enabled', p ? p.enabled : true, 'Show it on the sign-in page'),
        checkbox('createUsers', p ? p.createUsers : true, 'Make an account for anyone it signs in',
          'Otherwise only people already invited here can sign in.'),
        checkbox('linkByEmail', p ? p.linkByEmail : google, 'Sign people in to the account that already has their email address',
          google ? 'Safe with Workspace domains set, as Google vouches for the organisation\'s addresses. Lets invited people and the first administrator use Google.'
            : 'Lets invited people and the first administrator use it. Turn it on only if every address it vouches for is one your organisation controls: guest accounts, or people who can edit their own email, could otherwise sign in as someone else.')),
      field(google ? 'Workspace domains' : 'Email domains', input('domains', (p?.domains ?? []).join(', '), { placeholder: 'example.com' }),
        google ? { hint: 'Your organisation\'s Google Workspace or Cloud Identity domains, checked against Google\'s own record of the organisation rather than the email address.' }
          : { optional: true, hint: 'Only these domains may sign in. Leave blank for any.' }),
      google ? googleFields(p) : null,
      roleChoices(p?.defaultRoles ?? ['viewer'], { name: 'defaultRoles', legend: 'Everyone who signs in gets' }),
      h('fieldset', { class: 'adm-checks' }, h('legend', { text: 'Roles by group' }),
        h('small', { class: 'hint', text: GROUP_HINTS[vendor] }),
        rows, h('div', {}, btn('Add mapping', { small: true, icon: 'plus', onclick: () => rows.append(mappingRow('', '', about.group)) }))),
      h('details', {}, h('summary', { text: 'Advanced' }),
        h('div', { class: 'adm-form' },
          field('Scopes', input('scopes', (p?.scopes ?? []).join(' '), { placeholder: vendorScopes(vendor, p?.issuer).join(' ') || 'openid profile email' }), { optional: true }),
          h('div', { class: 'adm-row' },
            field('Email claim', input('emailClaim', claims.email ?? '', { placeholder: 'email' }), { optional: true }),
            field('Name claim', input('nameClaim', claims.name ?? '', { placeholder: 'name' }), { optional: true })),
          google ? null : field('Groups claim', input('groupsClaim', claims.groups ?? '', { placeholder: 'groups' }), { optional: true }))),
    ],
    onSubmit: async (v, form) => {
      const data = new FormData(form);
      const values = { ...v, defaultRoles: data.getAll('defaultRoles'), groups: data.getAll('groups'), groupRoles: data.getAll('groupRoles') };
      const found = checkProvider(values, others);
      if (!p && !values.clientSecret) found.push('enter the client secret');
      if (found.length) return found;
      const body = providerInput(values);
      const saved = await run(() => (p ? state.client.updateProvider(p.id, p.version, body) : state.client.createProvider(body)), `${body.name} is saved.`);
      if (!saved) return false;
      if (!p && may(state.me, 'identity:CheckIdentityProvider')) setTimeout(() => checkConnection(saved), 0);
      return [];
    },
  });
}

// Sign-in settings

function signInPage() {
  const settings = state.access.settings;
  const editable = may(state.me, 'identity:UpdateAccessSettings');
  const anon = checkbox('anonymousViewing', settings.anonymousViewing, 'Allow anonymous floor-plan viewing',
    'Anonymous viewers can open floor plans. Administration requires sign-in.');
  const local = checkbox('localSignIn', settings.localSignIn, 'Allow password sign-in',
    'When disabled, administrators retain password access. Single sign-on must be configured first.');
  const session = h('fieldset', { class: 'access-settings-group' }, h('legend', { text: 'Session duration' }),
    h('div', { class: 'adm-row' },
      field('Idle timeout (minutes)', input('sessionIdleMinutes', settings.sessionIdleMinutes, { type: 'number', min: 5, step: 1, required: true })),
      field('Maximum duration (hours)', input('sessionMaxHours', settings.sessionMaxHours, { type: 'number', min: 1, step: 1, required: true }))));
  const readOnly = card({ title: 'Access and sessions', icon: 'lock' }, h('dl', { class: 'adm-provider-meta' },
    h('dt', { text: 'Password sign-in' }), h('dd', { text: settings.localSignIn ? 'Allowed' : 'Administrators only' }),
    h('dt', { text: 'Anonymous floor-plan viewing' }), h('dd', { text: settings.anonymousViewing ? 'Allowed' : 'Disabled' }),
    h('dt', { text: 'Idle timeout' }), h('dd', { text: `${settings.sessionIdleMinutes} minutes` }),
    h('dt', { text: 'Maximum duration' }), h('dd', { text: `${settings.sessionMaxHours} hours` })));
  return {
    title: 'Sign-in settings',
    body: [h('div', { class: 'adm-narrow' }, editable
      ? editCard('Access and sessions', [
        h('fieldset', { class: 'access-settings-group' }, h('legend', { text: 'Sign-in and viewing' }), local, anon),
        session,
      ], {
        check: checkSettings,
        send: (v) => state.client.updateAccessSettings(settings.version, {
          anonymousViewing: v.anonymousViewing === 'on', localSignIn: v.localSignIn === 'on',
          sessionIdleMinutes: Number(v.sessionIdleMinutes), sessionMaxHours: Number(v.sessionMaxHours),
        }),
        done: 'The sign-in settings are saved. New sessions use them.',
      }) : readOnly)],
  };
}

// Audit log

async function showEvents(more = false) {
  const ev = state.events;
  if (more && (ev.loading || !ev.next)) return;
  const request = ++ev.queryTicket;
  const route = state.route;
  const cursor = more ? ev.next : undefined;
  ev.loading = true;
  ev.error = null;
  if (!more) { ev.items = []; ev.next = null; }
  render();
  try {
    const page = await state.client.events(eventQuery(ev.filters, { cursor }));
    if (request !== ev.queryTicket || state.route !== route) return;
    ev.items = more ? [...(ev.items ?? []), ...page.events] : page.events;
    ev.next = page.next ?? null;
  } catch (err) {
    if (request !== ev.queryTicket || state.route !== route) return;
    ev.error = { err, more };
  } finally {
    if (request === ev.queryTicket && state.route === route) {
      ev.loading = false;
      render();
    }
  }
}

/** filterEvents narrows the log to one value, such as one person's events, from an open row. */
function filterEvents(change) {
  Object.assign(state.events.filters, change);
  state.events.open.clear();
  showEvents();
}

const secondsWhen = (iso) => (iso ? new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' }) : '');
const option = (value, text, chosen, title) => h('option', { value, text, title, selected: chosen === value ? true : null });

function eventTypeOptions(chosen) {
  const groups = eventTypesByArea(state.events.types);
  const known = new Set(['', ...groups.flatMap((g) => [g.prefix, ...g.types.map((t) => t.type)])]);
  return [option('', 'Any event', chosen),
    known.has(chosen) ? null : option(chosen, eventTypeLabel(chosen), chosen),
    groups.map((g) => h('optgroup', { label: g.label }, option(g.prefix, `Anything in ${g.label}`, chosen),
      g.types.map((t) => option(t.type, eventTypeLabel(t.type), chosen, t.description))))];
}

function actorOptions(chosen) {
  const { auditUsers, auditTokens } = state.events;
  const choices = actorChoices({ users: auditUsers ?? [], tokens: auditTokens ?? [] });
  const groups = [...new Set(choices.map((c) => c.group))];
  return [option('', 'Anyone', chosen),
    chosen && !choices.some((c) => c.ref === chosen) ? option(chosen, chosen, chosen) : null,
    groups.map((g) => h('optgroup', { label: g }, choices.filter((c) => c.group === g).map((c) => option(c.ref, c.label, chosen))))];
}

function eventFilters() {
  const ev = state.events;
  const f = ev.filters;
  const custom = h('div', { class: 'adm-row', hidden: f.range !== 'custom' || null },
    field('From', input('since', f.since, { type: 'datetime-local' }), { optional: true }),
    field('Until', input('until', f.until, { type: 'datetime-local' }), { optional: true }));
  const places = [...state.index.values()].filter((n) => n.record.srn);
  const problems = h('ul', { class: 'adm-problems', role: 'alert' });
  const form = h('form', { class: 'adm-card access-event-filter', novalidate: true, 'aria-label': 'Filter audit events' },
    h('div', { class: 'adm-card-body adm-form' },
      h('div', { class: 'adm-event-filters' },
        field('What happened', h('select', { name: 'type', class: 'adm-select' }, eventTypeOptions(f.type))),
        field('Who', h('select', { name: 'actor', class: 'adm-select' }, actorOptions(f.actor))),
        field('Which resource', input('subject', f.subject, { list: 'event-subjects', placeholder: 'A resource name, or the start of one', spellcheck: 'false' })),
        field('When', h('select', {
          name: 'range', class: 'adm-select', onchange: (e) => { custom.hidden = e.target.value !== 'custom'; },
        }, TIME_RANGES.map((r) => option(r.id, r.label, f.range))))),
      h('datalist', { id: 'event-subjects' }, places.map((n) => h('option', { value: n.record.srn, label: n.record.name }))),
      custom, problems),
    h('footer', { class: 'adm-card-foot' },
      btn('Clear', { onclick: () => filterEvents({ type: '', actor: '', subject: '', range: 'week', since: '', until: '' }) }),
      btn('Show events', { kind: 'primary', type: 'submit', icon: 'search' })));
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    const v = Object.fromEntries(new FormData(form));
    const problem = eventFilterProblem(v);
    problems.replaceChildren(...(problem ? [h('li', { text: capitalised(problem) })] : []));
    if (problem) return;
    filterEvents({ type: v.type, actor: v.actor, subject: v.subject.trim(), range: v.range, since: v.since ?? '', until: v.until ?? '' });
  });
  return form;
}

function eventRow(item) {
  const ev = state.events;
  const e = item.event;
  const changed = changes(e.data);
  const facts = [
    ['What', [h('code', { class: 'adm-mono', text: e.type })]],
    ['Who', [item.actorName, ' ', h('code', { class: 'adm-mono', text: e.actor }), ' ',
      ev.filters.actor === e.actor ? null : btn('Only theirs', { small: true, onclick: () => filterEvents({ actor: e.actor }) })]],
    e.subject ? ['To', [item.subjectName ? `${item.subjectName} ` : null, h('code', { class: 'adm-mono', text: e.subject }), ' ',
      ev.filters.subject === e.subject ? null : btn('Only this', { small: true, onclick: () => filterEvents({ subject: e.subject }) })]] : null,
    ['When', [secondsWhen(e.time)]],
    ['Signed in with', [authMethodText(e.authmethod)]],
    e.requestid ? ['Request', [h('code', { class: 'adm-mono', text: e.requestid })]] : null,
    e.sourceip ? ['From', [h('code', { class: 'adm-mono', text: e.sourceip })]] : null,
  ].filter(Boolean);
  return h('details', {
    class: 'adm-event', open: ev.open.has(e.id) ? true : null,
    ontoggle: (x) => { if (x.target.open) ev.open.add(e.id); else ev.open.delete(e.id); },
  },
  h('summary', {},
    icon('chevronRight', { size: 14 }),
    h('span', { class: 'adm-event-what' }, h('span', { text: item.summary }),
      item.outcome === 'refused' ? badge('Refused', 'bad') : null),
    h('span', { class: 'adm-event-who', text: item.actorName }),
    h('time', { datetime: e.time, title: secondsWhen(e.time), text: when(e.time) })),
  h('div', { class: 'adm-event-body' },
    changed.length ? table(['Changed', 'Before', 'After'], changed.map((c) => h('tr', {},
      h('td', { text: c.label }), h('td', { class: 'adm-was', text: valueText(c.before) }), h('td', { text: valueText(c.after) })))) : null,
    h('dl', { class: 'adm-provider-meta' }, facts.map(([k, v]) => [h('dt', { text: k }), h('dd', {}, v)])),
    h('details', { class: 'adm-cedar' }, h('summary', { text: 'The whole event' }), h('pre', { class: 'adm-json', text: JSON.stringify(e, null, 2) }))));
}

function auditPage() {
  const ev = state.events;
  const items = ev.items ?? [];
  const f = ev.filters;
  const filtered = Boolean(f.type || f.actor || f.subject || f.range !== 'all');
  const status = ev.loading ? accessUI.status({ heading: 'Loading events…', loading: true })
    : ev.error ? accessUI.status({ heading: 'Could not load events', text: explain(ev.error.err).message, retry: () => showEvents(ev.error.more) }) : null;
  const pager = ev.next && !status ? btn('Load more', { onclick: () => showEvents(true), icon: 'chevronDown' }) : null;
  return {
    title: 'Audit log',
    body: [eventFilters(), accessUI.results({
      label: 'Audit events',
      count: items.length ? `${plural(items.length, 'event')}${ev.next ? ' shown' : ''}` : null,
      pager,
      body: [items.length ? h('div', { class: 'adm-events' }, items.map(eventRow)) : null, status,
        !items.length && !status ? empty({ icon: 'history', bare: true,
          title: filtered ? 'No events match' : 'No events yet',
          text: filtered ? 'Widen the time range or clear the filters.' : 'Sign-ins and administrative changes appear here.',
        }) : null],
    })],
  };
}

// Event subscriptions: events sent to a URL as they happen

const subscriptionName = (s) => s.description || s.url;
const patternChips = (patterns) => chips((patterns ?? []).map(patternLabel));

/** eventTypePicker ticks the events a subscription sends, by area; choosing a whole area or everything covers the rest. */
function eventTypePicker(chosen = []) {
  const groups = eventTypesByArea(state.events.types);
  const on = new Set(chosen);
  const known = new Set(['*', ...groups.flatMap((g) => [g.pattern, ...g.types.map((t) => t.type)])]);
  const box = (value, label, hint, area, whole = false) => h('label', { class: 'adm-check' },
    h('input', { type: 'checkbox', name: 'eventTypes', value, checked: on.has(value) ? true : null, 'data-area': area, 'data-whole': whole ? '' : null }),
    h('span', {}, h('strong', { text: label, style: 'font-weight:500' }), hint ? h('small', { text: hint }) : null));
  const el = h('fieldset', { class: 'adm-checks adm-event-types' }, h('legend', { text: 'Events to send' }),
    box('*', 'Every event', 'Including kinds Spaceweave adds later.', '', true),
    groups.map((g) => h('details', { class: 'adm-event-area', open: g.types.some((t) => on.has(t.type)) || on.has(g.pattern) ? true : null },
      h('summary', {}, g.label, h('small', { class: 'adm-muted', text: ` · ${plural(g.types.length, 'kind')}` })),
      box(g.pattern, `Everything in ${g.label}`, 'Including kinds added later.', g.area, true),
      h('div', { class: 'adm-event-area-types' }, g.types.map((t) => box(t.type, eventTypeLabel(t.type), t.description, g.area))))),
    [...on].filter((p) => !known.has(p)).map((p) => box(p, patternLabel(p), p, '')));
  // A covered box is shown ticked-or-not but disabled, so the form doesn't
  // send it; the server would accept the overlap, but the list would read wrong.
  const sync = () => {
    const all = el.querySelector('input[value="*"]').checked;
    const areas = new Set([...el.querySelectorAll('input[data-whole]:checked')].map((i) => i.dataset.area).filter(Boolean));
    for (const i of el.querySelectorAll('input[name=eventTypes]')) {
      if (i.value === '*') continue;
      i.disabled = all || (!i.hasAttribute('data-whole') && areas.has(i.dataset.area));
    }
  };
  el.addEventListener('change', sync);
  sync();
  return el;
}

/** subscriptionDialog creates a subscription, then shows its secret once, or edits one. */
function subscriptionDialog(s) {
  const noCatalogue = !(state.events.types ?? []).length;
  dialog({
    title: s ? `Edit ${subscriptionName(s)}` : 'Add event subscription', submit: s ? 'Save' : 'Add subscription',
    body: [s ? null : h('p', { text: 'Spaceweave sends each matching event to this URL as a signed POST request, and retries for up to three days until it is accepted.' }),
      field('URL', input('url', s?.url ?? '', { type: 'url', required: true, maxlength: MAX_SUBSCRIPTION_URL, placeholder: 'https://example.com/spaceweave-events', spellcheck: 'false' }),
        { hint: 'It must use https, unless it is on this machine.' }),
      field('Description', input('description', s?.description ?? '', { maxlength: MAX_SUBSCRIPTION_DESCRIPTION, placeholder: 'Ticketing system' }), { optional: true }),
      eventTypePicker(s?.eventTypes ?? []),
      noCatalogue ? field('Other event types', input('extraTypes', '', { placeholder: 'spaceweave.floorplans.*', spellcheck: 'false' }),
        { optional: true, hint: 'Exact event types or whole areas, separated by commas.' }) : null,
      checkbox('enabled', s ? s.enabled : true, 'Send events', 'Turned off, nothing is sent to it until it is turned on again.')],
    onSubmit: async (v, form) => {
      const eventTypes = [...new FormData(form).getAll('eventTypes'), ...splitList(v.extraTypes)];
      const found = checkSubscription({ ...v, eventTypes });
      if (found.length) return found;
      const body = subscriptionInput(v, eventTypes);
      if (s) {
        return (await run(() => state.client.updateEventSubscription(s.id, s.version, body), `${subscriptionName(body)} is saved.`)) ? [] : false;
      }
      const made = await run(() => state.client.createEventSubscription(body), (r) => `${subscriptionName(r.subscription)} is added.`);
      if (!made) return false;
      go(`webhook/${made.subscription.id}`);
      setTimeout(() => secretDialog({
        title: 'Its signing secret', label: 'Signing secret', secret: made.secret,
        lead: 'Every delivery is signed with this secret, so your receiver can check that it came from Spaceweave and wasn\'t changed on the way. Store it with the receiver now: you won\'t see it again.',
      }));
      return [];
    },
  });
}

function rotateDialog(s) {
  dialog({
    title: 'Make a new signing secret?', submit: 'Make new secret',
    body: [h('p', { text: `The new secret is shown once. For the next ${PREVIOUS_SECRET_HOURS} hours every delivery is signed with the old secret as well as the new one, so the receiver can switch over without turning any away. After that only the new one signs.` })],
    onSubmit: async () => {
      const r = await run(() => state.client.rotateEventSubscriptionSecret(s.id), '');
      if (!r) return false;
      const until = r.subscription.previousSecretExpiresAt;
      setTimeout(() => secretDialog({
        title: 'The new signing secret', label: 'Signing secret', secret: r.secret,
        lead: 'Give the receiver this secret. You won\'t see it again.',
        extra: [h('p', { class: 'adm-muted', text: `The old secret keeps signing deliveries too${until ? ` until ${when(until)}` : ` for ${PREVIOUS_SECRET_HOURS} hours`}.` })],
      }));
      return [];
    },
  });
}

const turnOn = (s) => run(() => state.client.updateEventSubscription(s.id, s.version, subscriptionInput({ ...s, enabled: true }, s.eventTypes)),
  `${subscriptionName(s)} is on. Deliveries start again.`);
const turnOff = (s) => run(() => state.client.updateEventSubscription(s.id, s.version, subscriptionInput({ ...s, enabled: false }, s.eventTypes)),
  `${subscriptionName(s)} is off.`);

function deleteSubscription(s) {
  confirmDialog(subscriptionName(s), 'subscription', () => run(async () => {
    await state.client.deleteEventSubscription(s.id);
    // Off its page first: the refresh that follows would ask for it.
    history.replaceState(null, '', '#webhooks');
  }, `${subscriptionName(s)} is deleted.`), null, 'Nothing more is sent to its URL, and its deliveries are forgotten. This can\'t be undone.');
}

const sendTest = (s) => run(() => state.client.testEventSubscription(s.id), 'A test event is on its way. It shows under Deliveries.');

function subscriptionActions(s, detail = false) {
  const update = may(state.me, 'events:UpdateSubscription');
  return moreMenu([
    !detail && update && { label: 'Edit', icon: 'pencil', onclick: () => subscriptionDialog(s) },
    !detail && may(state.me, 'events:TestSubscription') && { label: 'Send test event', icon: 'send', onclick: () => sendTest(s) },
    update && (s.enabled ? { label: 'Turn off', icon: 'close', onclick: () => turnOff(s) } : { label: 'Turn on', icon: 'check', onclick: () => turnOn(s) }),
    may(state.me, 'events:RotateSubscriptionSecret') && { label: 'Make new signing secret', icon: 'key', onclick: () => rotateDialog(s) },
    may(state.me, 'events:DeleteSubscription') && { label: 'Delete', icon: 'trash', danger: true, onclick: () => deleteSubscription(s) },
  ].filter(Boolean));
}

function stateCell(s) {
  const st = subscriptionState(s);
  return h('div', {}, badge(st.label, st.tone),
    s.disabledReason === 'failing' ? h('span', { class: 'sub', text: 'Turned off because deliveries kept failing' }) : null);
}

function webhooksPage() {
  const all = state.events.subscriptions ?? [];
  const query = state.access.subscriptionQuery;
  const list = all.filter((sub) => matchesAccess(query, sub.description, sub.url));
  const body = list.length ? table(['Subscription', 'Events', 'Status', ''], list.map((sub) => h('tr', {},
    h('td', {}, named('send', subscriptionName(sub), sub.description ? sub.url : null,
      may(state.me, 'events:GetSubscription') ? detailHref('webhook', sub.id) : null)),
    h('td', {}, patternChips(sub.eventTypes)), h('td', {}, stateCell(sub)),
    h('td', {}, h('div', { class: 'row-actions' }, subscriptionActions(sub))))))
    : empty({ icon: 'send', title: query ? 'No subscriptions match' : 'No event subscriptions',
      text: query ? 'Try another name or URL.' : 'Send signed event notifications to your own systems.', bare: true });
  return {
    title: 'Event subscriptions',
    actions: [accessAction('events:CreateSubscription', 'Add subscription', { kind: 'primary', icon: 'plus', onclick: () => subscriptionDialog() })],
    body: [accessUI.results({ label: 'Event subscriptions', filters: [accessSearch('subscriptionQuery', 'Search subscriptions')],
      count: listCount(list.length, all.length, 'subscriptions'), body })],
  };
}

function deliveriesCard(s) {
  const ev = state.events;
  const list = ev.deliveries;
  const reload = async () => {
    try {
      ev.deliveries = (await state.client.eventDeliveries(s.id)).deliveries;
    } catch (err) {
      toast(explain(err).message, true);
    }
    render();
  };
  const rows = (list ?? []).flatMap((d) => {
    const st = deliveryState(d.status);
    const last = lastAttempt(d);
    const open = ev.openDeliveries.has(d.id);
    const toggle = h('button', {
      type: 'button', class: 'adm-icon-btn', 'aria-expanded': String(open), 'aria-label': open ? 'Hide attempts' : 'Show attempts',
      onclick: () => { if (open) ev.openDeliveries.delete(d.id); else ev.openDeliveries.add(d.id); render(); },
    }, icon(open ? 'chevronDown' : 'chevronRight', { size: 14 }));
    return [h('tr', {},
      h('td', {}, toggle),
      h('td', {}, h('span', { text: eventTypeLabel(d.eventType) }), h('span', { class: 'sub adm-mono', text: d.eventType })),
      h('td', {}, badge(st.label, st.tone), d.nextAttemptAt ? h('span', { class: 'sub', text: `Next try ${when(d.nextAttemptAt)}` }) : null),
      h('td', {}, num(d.attempts)),
      h('td', { text: answerText(last) }),
      h('td', { text: last ? `${last.latencyMs} ms` : '—' }),
      h('td', { text: when(d.createdAt) }),
      h('td', {}, h('div', { class: 'row-actions' }, accessAction('events:RedeliverEvent', 'Redeliver', {
        small: true, icon: 'refresh',
        onclick: () => run(() => state.client.redeliverEvent(s.id, d.id), 'Sending it again now.'),
      })))),
    open ? h('tr', { class: 'adm-attempts' }, h('td', { colspan: '8' }, d.attemptLog.length
      ? table(['Attempt', 'Answer', 'Time taken', 'Problem'], d.attemptLog.map((a, i) => h('tr', {},
        h('td', { text: `${i + 1}. ${secondsWhen(a.at)}` }), h('td', { text: answerText(a) }), h('td', { text: `${a.latencyMs} ms` }),
        h('td', { class: 'adm-muted', text: a.error ?? '' }))))
      : h('p', { class: 'adm-muted', style: 'margin:0', text: 'Not tried yet.' }))) : null];
  }).filter(Boolean);
  return card({ title: 'Deliveries', icon: 'history', actions: [btn('Refresh', { small: true, icon: 'refresh', onclick: reload })] },
    list === null ? h('p', { class: 'adm-muted', style: 'margin:0', text: 'You don\'t have permission to see its deliveries.' })
      : list.length ? table(['', 'Event', 'Status', 'Attempts', 'Last answer', 'Time taken', 'When', ''], rows)
        : empty({ icon: 'send', title: 'Nothing sent yet', text: 'Send a test event to check the receiver.', bare: true, actions: [accessAction('events:TestSubscription', 'Send test event', { icon: 'send', onclick: () => sendTest(s) })] }));
}

function subscriptionPage() {
  const s = state.events.subscription;
  const st = subscriptionState(s);
  const rotated = s.previousSecretExpiresAt && Date.parse(s.previousSecretExpiresAt) > Date.now();
  const note = s.disabledReason === 'failing'
    ? card({ cls: 'danger', title: 'Turned off because deliveries kept failing', icon: 'info' },
      h('p', { class: 'adm-muted', style: 'margin:0', text: `Every delivery failed for three days${s.failingSince ? `, from ${when(s.failingSince)}` : ''}, so Spaceweave stopped sending. Fix the receiver, send a test event to check it, then turn the subscription on again.` }),
      h('div', {}, accessAction('events:UpdateSubscription', 'Turn on', { kind: 'primary', icon: 'check', onclick: () => turnOn(s) })))
    : s.enabled && s.failingSince
      ? card({ title: 'Deliveries are failing', icon: 'info' },
        h('p', { class: 'adm-muted', style: 'margin:0', text: `Deliveries have failed since ${when(s.failingSince)}. If none succeeds within three days of that, Spaceweave turns the subscription off.` }))
      : null;
  return {
    title: subscriptionName(s), srn: s.srn, crumbs: [['Event subscriptions', '#webhooks']],
    actions: [accessAction('events:TestSubscription', 'Send test event', { icon: 'send', onclick: () => sendTest(s) }),
      accessAction('events:UpdateSubscription', 'Edit', { icon: 'pencil', onclick: () => subscriptionDialog(s) }),
      subscriptionActions(s, true)],
    body: [note,
      card({ title: 'Subscription', icon: 'send' }, h('dl', { class: 'adm-provider-meta' },
        h('dt', { text: 'URL' }), h('dd', {}, h('code', { class: 'adm-mono', text: s.url })),
        h('dt', { text: 'Status' }), h('dd', {}, badge(st.label, st.tone)),
        h('dt', { text: 'Events' }), h('dd', {}, patternChips(s.eventTypes)),
        h('dt', { text: 'Signing secret' }), h('dd', {}, s.secretHint ? h('code', { class: 'adm-mono', text: `…${s.secretHint}` }) : 'Set',
          rotated ? h('span', { class: 'adm-muted', text: ` · the previous one signs too until ${when(s.previousSecretExpiresAt)}` }) : null),
        h('dt', { text: 'Added' }), h('dd', { text: when(s.createdAt) }),
        h('dt', { text: 'Changed' }), h('dd', { text: when(s.updatedAt) }))),
      deliveriesCard(s)].filter(Boolean),
  };
}

// ---- policies: what users, groups and application tokens may do, as IAM has it

const PRINCIPAL_NOUNS = { user: 'User', group: 'User group', token: 'Application token' };
const PRINCIPAL_SECTIONS = { user: ['users', 'People'], group: ['groups', 'User groups'], token: ['api-tokens', 'Application tokens'] };
const groupNames = () => new Map((state.access.roles?.groups ?? []).map((r) => [r.id, r.name]));
const canOpenDetail = (list, get) => may(state.me, `identity:${list}`) && may(state.me, `identity:${get}`);
const policyLink = (id, name = id) => canOpenDetail('ListPolicies', 'GetPolicy')
  ? h('a', { href: detailHref('policy', id), text: name }) : h('span', { text: name });
const srnCode = (srn) => h('code', { class: 'adm-mono', text: srn });

function detailPage(detail) {
  if (detail.kind === 'policy') return policyPage();
  if (detail.kind === 'webhook') return subscriptionPage();
  if (detail.kind === 'group') return groupPage(detail.id);
  if (detail.kind === 'user') return userPage(detail.id);
  return principalPage(detail);
}

/** The JSON editor: a textarea whose findings come from the server's validation as you type. */
function policyEditor(text, kind, name = 'document') {
  const area = h('textarea', { name, class: 'adm-json', spellcheck: 'false', 'aria-label': 'Policy document (JSON)' });
  area.value = text;
  const list = h('ul', { class: 'adm-findings', 'aria-live': 'polite' });
  let timer = 0;
  let asked = 0;
  const check = async () => {
    const ticket = ++asked;
    const syntax = jsonProblem(area.value);
    if (syntax) {
      list.replaceChildren(h('li', {}, badge('Error', 'bad'), h('span', { text: syntax })));
      return;
    }
    try {
      const { findings } = await state.client.validatePolicy(area.value, kindOf());
      if (ticket !== asked) return;
      list.replaceChildren(...(findings.length ? findings.map((f) => h('li', {},
        badge(FINDING_LABELS[f.severity] ?? f.severity, FINDING_TONES[f.severity] ?? ''),
        h('span', { text: `${f.statement >= 0 ? `Statement ${f.statement + 1}${f.sid ? ` (${f.sid})` : ''}: ` : ''}${f.message}` }),
        h('code', { text: f.code })))
        : [h('li', {}, badge('No findings', 'ok'))]));
    } catch (err) {
      list.replaceChildren(h('li', { text: explain(err).message }));
    }
  };
  let kindOf = () => kind;
  area.addEventListener('input', () => { clearTimeout(timer); timer = setTimeout(check, 400); });
  setTimeout(check);
  return {
    el: h('div', { class: 'adm-field' }, h('span', {}, 'Policy document ', h('small', { text: 'JSON with a Version and a list of statements. Each statement allows or denies actions on resources, optionally under conditions.' })), area, list),
    recheck: (k) => { kindOf = () => k; check(); },
  };
}

/** Sends a document and shows the server's findings when it refuses it. */
async function sendDocument(send, done) {
  try {
    const result = await send();
    await refresh();
    toast(done);
    return result ?? true;
  } catch (err) {
    const problems = err.body?.problems ?? [];
    if (err.status === 422 && problems.length) return problems;
    toast(explain(err).message, true);
    return false;
  }
}

// Users, groups and application tokens: their Permissions and Access
// advisor tabs, and the pages that hold them.

/** simulateAs opens the policy simulator with this principal chosen. */
function simulateAs(kind, id) {
  const last = state.iam.simInput ?? { actions: 'floorplans:*', resources: '', currentTime: '', authMethod: '' };
  state.iam.simInput = { ...last, principal: `${kind}:${id}` };
  go('simulator');
}

function permissionsBody(kind, id) {
  const perms = state.iam.permissions;
  if (!perms) return [accessUI.status({ heading: 'Permissions unavailable', text: 'Your current access does not include this information.' })];
  const names = groupNames();
  const direct = (via) => via === 'direct';
  const managed = perms.attached.map((p) => h('tr', {},
    h('td', {}, policyLink(p.id, p.name)),
    h('td', { text: POLICY_TYPES[p.type] ?? p.type }),
    h('td', { text: viaText(p.via, names) }),
    h('td', {}, h('div', { class: 'row-actions' }, direct(p.via) && !p.fixed && may(state.me, 'identity:DetachPrincipalPolicy')
      ? btn('Detach', { small: true, kind: 'ghost-danger', onclick: () => confirmDialog(p.name, 'policy', () => run(() => state.client.detachPolicy(kind, id, p.id), `${p.name} is detached.`), null, `${perms.name} loses what ${p.name} allows. The policy itself is kept.`, 'Detach') })
      : p.fixed ? h('small', { class: 'adm-muted', text: 'Built-in' }) : null))));
  const inline = perms.inline.map((p) => h('tr', {},
    h('td', {}, h('strong', { text: p.name, style: 'font-weight:500' })),
    h('td', { text: 'Inline' }),
    h('td', { text: viaText(p.via, names) }),
    h('td', {}, h('div', { class: 'row-actions' },
      btn(direct(p.via) && may(state.me, 'identity:PutPrincipalPolicy') ? 'Edit' : 'View',
        { small: true, onclick: () => inlineDialog(kind, id, p, !direct(p.via) || !may(state.me, 'identity:PutPrincipalPolicy')) }),
      direct(p.via) ? accessAction('identity:DeletePrincipalPolicy', 'Delete', { small: true, kind: 'ghost-danger', onclick: () => confirmDialog(p.name, 'inline policy', () => run(() => state.client.deleteInlinePolicy(kind, id, p.name), `${p.name} is deleted.`), null, `An inline policy belongs to ${perms.name} alone; deleting it can't be undone.`) }) : null))));
  const rows = [...managed, ...inline];
  const out = [
    card({ title: `Permissions policies (${rows.length})`, icon: 'doc', actions: [
      may(state.me, 'identity:ListPolicies') ? accessAction('identity:AttachPrincipalPolicy', 'Attach policies', { icon: 'plus', onclick: () => attachDialog(kind, id, perms) }) : null,
      accessAction('identity:PutPrincipalPolicy', 'Add inline policy', { icon: 'pencil', onclick: () => inlineDialog(kind, id) })] },
    h('p', { class: 'adm-muted', style: 'margin:0', text: kind === 'group'
      ? 'Everyone in the group holds these. A request is allowed only if one of a person\'s policies allows it, nothing denies it, and their permissions boundary and the guardrails allow it too.'
      : 'A request is allowed only if one of these allows it, nothing denies it, and the permissions boundary and guardrails allow it too.' }),
    rows.length ? table(['Policy', 'Type', 'Attached', ''], rows)
      : empty({ icon: 'doc', title: 'No permissions', text: 'Everything is denied until a policy allows it. Attach a managed policy, or add an inline one.', bare: true })),
  ];
  if (kind !== 'group') {
    out.push(card({ title: 'Permissions boundary', icon: 'shield', actions: [
      may(state.me, 'identity:ListPolicies') ? accessAction('identity:PutPermissionsBoundary', perms.boundary ? 'Change boundary' : 'Set boundary', { onclick: () => boundaryDialog(kind, id, perms) }) : null,
      perms.boundary ? accessAction('identity:DeletePermissionsBoundary', 'Remove boundary', { kind: 'ghost-danger', onclick: () => confirmDialog(perms.boundary.name, 'boundary', () => run(() => state.client.deleteBoundary(kind, id), 'The boundary is removed.'), null, `${perms.name}'s policies alone decide again.`, 'Remove') }) : null] },
    h('p', { class: 'adm-muted', style: 'margin:0', text: 'A boundary is the most this one may do: its policies grant nothing beyond it. It grants nothing on its own.' }),
    perms.boundary ? h('p', {}, policyLink(perms.boundary.id, perms.boundary.name), ' · ', srnCode(perms.boundary.srn)) : h('p', { class: 'adm-muted', text: 'Not set.' })));
  }
  out.push(card({ title: `Actions allowed somewhere (${perms.actions.length})`, icon: 'check', actions: [
    accessAction('identity:SimulatePrincipalPolicy', 'Test in the policy simulator', { icon: 'check', onclick: () => simulateAs(kind, id) })] },
  h('p', { class: 'adm-muted', style: 'margin:0', text: 'What some policy allows on some resource, before the boundary, guardrails and each request\'s resource and conditions. The policy simulator decides one request exactly.' }),
  perms.actions.length ? h('details', {}, h('summary', { text: 'Show actions' }), chips(perms.actions)) : h('p', { class: 'adm-muted', text: 'None.' })));
  return out;
}

const ADVISOR_TEXT = {
  user: 'When this person last used each action, newest first. Times are updated at most once a minute. Use it to find permissions nobody needs.',
  token: 'When this token last used each action, newest first. Times are updated at most once a minute. Use it to find permissions nobody needs.',
  group: 'When anyone in the group last used each action its policies allow, newest first. Use is recorded per person, not per policy, so a member may have used an action through another of their groups or policies. Actions nobody has used aren\'t listed.',
};

function advisorBody(kind) {
  if (!state.iam.accessed) return [accessUI.status({ heading: 'Access history unavailable', text: 'Your current access does not include this information.' })];
  const rows = advisorRows(state.iam.accessed ?? []);
  return [card({ title: 'Access advisor', icon: 'history' },
    h('p', { class: 'adm-muted', style: 'margin:0', text: ADVISOR_TEXT[kind] }),
    rows.length ? table(['Service', 'Action', 'Last used'], rows.flatMap((r) => r.actions.map((a, i) => h('tr', {},
      h('td', { text: i ? '' : r.service }), h('td', {}, h('code', { text: a.action })), h('td', { text: when(a.at) })))))
      : empty({ icon: 'history', title: 'Nothing used yet', text: kind === 'group' ? 'Actions appear here once a member has used one the group allows.' : 'Actions appear here once they have been used.', bare: true }))];
}

/** principalPage is an application token's page. */
function principalPage({ kind, id }) {
  const perms = state.iam.permissions;
  const [section, sectionTitle] = PRINCIPAL_SECTIONS[kind];
  const tabs = [['permissions', 'Permissions'], ['advisor', 'Access advisor']];
  const tab = pickTab(tabs);
  return {
    title: perms.name, srn: perms.srn, crumbs: [[sectionTitle, `#${section}`]], tabs, tab,
    body: tab === 'advisor' ? advisorBody(kind) : permissionsBody(kind, id),
  };
}

function groupPage(id) {
  const perms = state.iam.permissions;
  const group = (state.access.roles?.groups ?? []).find((r) => r.id === id) ?? { id, name: perms?.name ?? id, builtIn: true };
  const members = state.iam.members ?? [];
  const tabs = [['members', `Members (${members.length})`], ['permissions', 'Permissions'], ['advisor', 'Access advisor']];
  const tab = pickTab(tabs);
  const lead = h('p', { class: 'adm-muted adm-lead', text: group.description || 'No description.' });
  let body;
  if (tab === 'members') {
    const lastAdmin = id === 'administrator' && activeMembers(members) <= 1;
    body = [lead, card({ title: 'Members', icon: 'users', actions: [may(state.me, 'identity:ListUsers') ? accessAction('identity:AddUserToGroup', 'Add people', { kind: 'primary', icon: 'plus', onclick: () => addPeopleDialog(group, members) }) : null] },
      members.length ? table(['Name', 'Email', 'Status', 'Added', ''], members.map((m) => {
        const protectedAdmin = lastAdmin && m.status === 'active';
        const name = m.name + (m.id === state.me.id ? ' (you)' : '');
        return h('tr', {},
          h('td', {}, canOpenDetail('ListUsers', 'GetUser') ? h('a', { href: detailHref('user', m.id), text: name }) : name),
          h('td', { text: m.email }),
          h('td', {}, badge(capitalised(m.status), USER_TONES[m.status] ?? '')),
          h('td', { text: m.addedAt ? when(m.addedAt) : 'Not recorded' }),
          h('td', {}, h('div', { class: 'row-actions' }, accessAction('identity:RemoveUserFromGroup', 'Remove', {
            small: true, kind: 'ghost-danger', disabled: protectedAdmin,
            title: protectedAdmin ? 'Someone must always be able to manage access. Add another administrator first.' : undefined,
            onclick: () => confirmDialog(m.name, 'member', () => run(() => state.client.removeGroupMember(id, m.id), `${m.name} is removed from ${group.name}.`),
              null, `${m.name} loses everything ${group.name}'s policies allow, unless another of their groups allows it too.`, 'Remove'),
          }))));
      }))
        : empty({ icon: 'users', title: 'No members', text: 'Add people to give them what this group\'s policies allow.', bare: true }))];
  } else if (tab === 'permissions') {
    body = [lead, ...permissionsBody('group', id)];
  } else {
    body = [lead, ...advisorBody('group')];
  }
  return {
    title: group.name, srn: perms?.srn, crumbs: [['User groups', '#groups']], tabs, tab, body,
    actions: group.builtIn ? [h('span', { class: 'adm-badge', text: 'Built-in' })] : [
      accessAction('identity:UpdateGroup', 'Rename', { icon: 'pencil', onclick: () => roleDialog(group) }),
      accessAction('identity:DeleteGroup', 'Delete', { icon: 'trash', kind: 'ghost-danger', onclick: () => confirmDialog(group.name, 'group', async () => {
        if (await run(() => state.client.deleteGroup(group.id, group.version), `${group.name} is deleted.`)) go('groups');
      }, null, `Its ${memberCountText(members.length)} lose everything it allows, and its inline policies are deleted. This can't be undone.`) }),
    ],
  };
}

/** addPeopleDialog searches active people not in the group and adds those ticked. */
function addPeopleDialog(group, members) {
  const list = h('div', { class: 'adm-checks adm-picker', role: 'group', 'aria-label': 'People' }, h('p', { class: 'adm-muted', text: 'Loading people…' }));
  const picked = new Set();
  let everyone = [];
  const show = (query) => {
    const found = candidates(everyone, members, query);
    list.replaceChildren(...(found.length ? found.map((u) => h('label', { class: 'adm-check' },
      h('input', { type: 'checkbox', name: 'userIds', value: u.id, checked: picked.has(u.id) ? true : null,
        onchange: (e) => { if (e.target.checked) picked.add(u.id); else picked.delete(u.id); } }),
      h('span', {}, h('strong', { text: u.name, style: 'font-weight:500' }), h('small', { text: u.email }))))
      : [h('p', { class: 'adm-muted', text: everyone.length ? 'No one else matches. Only active people who aren\'t in the group are listed.' : 'Everyone active is already in the group.' })]));
  };
  const search = h('input', { type: 'search', placeholder: 'Search by name or email', 'aria-label': 'Search people', autocomplete: 'off',
    oninput: (e) => show(e.target.value), onkeydown: (e) => { if (e.key === 'Enter') e.preventDefault(); } });
  dialog({
    title: `Add people to ${group.name}`, submit: 'Add',
    body: [h('label', { class: 'adm-search-box' }, icon('search', { size: 16 }), search), list],
    onSubmit: async () => {
      if (!picked.size) return ['choose at least one person'];
      const n = picked.size;
      return (await run(() => state.client.addGroupMembers(group.id, [...picked]), `${n === 1 ? '1 person is' : `${n} people are`} added to ${group.name}.`)) ? [] : false;
    },
  });
  state.client.users({ status: 'active', count: 200 }).then((p) => { everyone = p.users; show(search.value); })
    .catch((err) => list.replaceChildren(h('p', { class: 'adm-muted', text: explain(err).message })));
}

function userPage(id) {
  const perms = state.iam.permissions;
  const u = state.iam.user;
  const roles = state.access.roles?.groups ?? [];
  const tabs = [['groups', `Groups (${u.roles.length})`], ['permissions', 'Permissions'], ['advisor', 'Access advisor']];
  const tab = pickTab(tabs);
  const change = state.access.roles ? accessAction('identity:UpdateUser', 'Change groups', { icon: 'shield', onclick: () => userRolesDialog(u) }) : null;
  let body;
  if (tab === 'groups') {
    const held = u.roles.map((g) => roles.find((r) => r.id === g) ?? { id: g, name: g, policies: [] });
    const openGroup = canOpenDetail('ListGroups', 'GetGroup');
    body = [card({ title: 'Groups', icon: 'users', actions: [change] },
      h('p', { class: 'adm-muted', style: 'margin:0', text: `${u.name} holds every policy attached to these groups.` }),
      held.length ? table(['Group', 'Description', 'Policies'], held.map((g) => row(openGroup ? `group/${g.id}` : null, [
        openGroup ? h('a', { href: detailHref('group', g.id), text: g.name }) : g.name, h('span', { class: 'adm-muted', text: g.description ?? '' }),
        g.policies?.length ? chips(g.policies) : h('span', { class: 'adm-muted', text: 'None' })])))
        : empty({ icon: 'users', title: 'In no groups', text: 'They can do only what their own policies allow.', bare: true }))];
  } else {
    body = tab === 'advisor' ? advisorBody('user') : permissionsBody('user', id);
  }
  return {
    title: u.name, srn: perms?.srn ?? u.srn, crumbs: [['People', '#users']], tabs, tab, body,
    actions: [u.email ? h('span', { class: 'adm-muted', text: u.email }) : null, u.status ? badge(capitalised(u.status), USER_TONES[u.status] ?? '') : null].filter(Boolean),
  };
}

function attachDialog(kind, id, perms) {
  const held = new Set(perms.attached.filter((p) => p.via === 'direct').map((p) => p.id));
  state.client.policies({ kind: 'identity' }).then(({ policies }) => {
    const choices = policies.filter((p) => !held.has(p.id));
    dialog({
      title: `Add permissions to ${perms.name}`, submit: 'Add permissions',
      body: [h('p', { text: 'Attach managed policies. A change to a customer managed policy reaches everyone it is attached to.' }),
        h('fieldset', { class: 'adm-checks' }, h('legend', { text: 'Policies' }), choices.map((p) => h('label', { class: 'adm-check' },
          h('input', { type: 'checkbox', name: 'policies', value: p.id }),
          h('span', {}, h('strong', { text: p.name, style: 'font-weight:500' }), h('small', { text: `${POLICY_TYPES[p.type]} · ${p.description}` })))))],
      onSubmit: async (_, form) => {
        const chosen = new FormData(form).getAll('policies');
        if (!chosen.length) return ['choose at least one policy'];
        return (await run(async () => { for (const p of chosen) await state.client.attachPolicy(kind, id, p); }, `${plural(chosen.length, 'policy').replace('policys', 'policies')} attached.`)) ? [] : false;
      },
    });
  }).catch((err) => toast(explain(err).message, true));
}

function boundaryDialog(kind, id, perms) {
  state.client.policies({ kind: 'identity' }).then(({ policies }) => {
    dialog({
      title: `Permissions boundary for ${perms.name}`, submit: 'Set boundary',
      body: [h('p', { text: 'Choose the managed policy that is the most this principal may ever do.' }),
        field('Policy', h('select', { name: 'policy', class: 'adm-select' }, policies.map((p) => h('option', {
          value: p.id, text: `${p.name} (${POLICY_TYPES[p.type]})`, selected: perms.boundary?.id === p.id ? true : null,
        }))))],
      onSubmit: async (v) => ((await run(() => state.client.putBoundary(kind, id, v.policy), 'The boundary is set.')) ? [] : false),
    });
  }).catch((err) => toast(explain(err).message, true));
}

function inlineDialog(kind, id, existing, readOnly = false) {
  if (readOnly) {
    dialog({ title: existing.name, cancel: 'Close', body: [h('pre', { class: 'adm-json', text: prettyPolicy(existing.document) })], onSubmit: () => {} });
    return;
  }
  const editor = policyEditor(existing ? prettyPolicy(existing.document) : policyStarter(), 'identity');
  dialog({
    title: existing ? `Edit ${existing.name}` : 'Create inline policy', submit: existing ? 'Save policy' : 'Create policy',
    body: [existing ? h('input', { type: 'hidden', name: 'name', value: existing.name })
      : field('Policy name', input('name', '', { required: true, maxlength: 128, placeholder: 'EditFloorL3' }), { hint: 'Letters, digits and +=,.@_-.' }),
    editor.el],
    onSubmit: async (v) => {
      const found = [...checkPolicyName(v.name), jsonProblem(v.document)].filter(Boolean);
      if (found.length) return found;
      return (await sendDocument(() => state.client.putInlinePolicy(kind, id, v.name.trim(), v.document), `${v.name.trim()} is saved.`)) === true ? [] : false;
    },
  });
}

// Policies

function policiesPage() {
  const iam = state.iam;
  const f = iam.filters;
  const list = filterPolicies(iam.policies, f);
  const select = (key, label, options) => accessUI.select(label, f[key], [['', label], ...Object.entries(options)],
    (value) => { f[key] = value; render(); });
  const filters = [
    accessUI.search('Search policies', f.query, (query) => { f.query = query; render(); }, 'Search by name or description'),
    select('type', 'All types', POLICY_TYPES), select('kind', 'All uses', POLICY_KINDS),
  ];
  const rows = list.length ? table(['Policy name', 'Type', 'Used as', 'Attached entities', 'Description'], list.map((policy) =>
    h('tr', {},
      h('td', {}, named('doc', policy.name, null, may(state.me, 'identity:GetPolicy') ? detailHref('policy', policy.id) : null)),
      h('td', {}, badge(POLICY_TYPES[policy.type], policy.type === 'spaceweave-managed' ? 'info' : '')),
      h('td', { text: POLICY_KINDS[policy.kind] ?? policy.kind }),
      h('td', { class: 'num' }, num(policy.attachmentCount)), h('td', { text: policy.description || '—' }))))
    : empty({ icon: 'doc', title: f.query || f.type || f.kind ? 'No policies match' : 'No policies yet', bare: true });
  return {
    title: 'Policies', actions: [accessAction('identity:CreatePolicy', 'Create policy', { kind: 'primary', icon: 'plus', onclick: createPolicyDialog })],
    body: [accessUI.results({ label: 'Policies', filters, count: listCount(list.length, (iam.policies ?? []).length, 'policies'), body: rows })],
  };
}

function createPolicyDialog() {
  const editor = policyEditor(policyStarter(), 'identity');
  const form = dialog({
    title: 'Create policy', submit: 'Create policy',
    body: [field('Policy name', input('name', '', { required: true, maxlength: 128, placeholder: 'LondonFacilitiesAccess' }), { hint: 'Letters, digits and +=,.@_-; it can\'t be changed later.' }),
      field('Description', input('description', '', { maxlength: MAX_POLICY_DESCRIPTION }), { optional: true }),
      field('Use as', h('select', { name: 'kind', class: 'adm-select', onchange: (e) => {
        form.querySelector('textarea').value = policyStarter(e.target.value);
        editor.recheck(e.target.value);
      } }, Object.entries(POLICY_KINDS).map(([v, t]) => h('option', { value: v, text: t }))),
      { hint: 'A permissions policy is attached to users, groups and tokens, or set as a boundary. A guardrail is attached to the organisation or a site and limits everyone there.' }),
      editor.el],
    onSubmit: async (v) => {
      const found = [...checkPolicyName(v.name), jsonProblem(v.document)].filter(Boolean);
      if (found.length) return found;
      const made = await sendDocument(() => state.client.createPolicy({ name: v.name.trim(), kind: v.kind, document: v.document,
        ...(v.description.trim() ? { description: v.description.trim() } : {}) }), `${v.name.trim()} is created.`);
      if (Array.isArray(made)) return made;
      if (!made) return false;
      go(`policy/${made.id}`);
      return [];
    },
  });
}

function policyPage() {
  const iam = state.iam;
  const p = iam.policy;
  const customer = p.type === 'customer-managed';
  const tabs = [['permissions', 'Permissions'], ['versions', iam.versions ? `Policy versions (${iam.versions.length})` : 'Policy versions'], ['entities', iam.entities ? `Entities attached (${iam.entities.length})` : 'Entities attached']];
  const tab = pickTab(tabs);
  const reload = async () => { await loadSection(); render(); };
  const act = async (change, done) => { if (await run(change, done)) await reload().catch(() => {}); };
  let body;
  if (tab === 'versions' && !iam.versions || tab === 'entities' && !iam.entities) {
    body = [accessUI.status({ heading: 'Details unavailable', text: 'This information could not be loaded with your current access.' })];
  } else if (tab === 'versions') {
    body = [card({ title: 'Versions', actions: customer ? [accessAction('identity:CreatePolicyVersion', 'Edit (new version)', { icon: 'pencil', onclick: () => versionDialog(p, iam.versions) })] : [] },
      h('p', { class: 'adm-muted', style: 'margin:0', text: `Each edit is a new version, up to ${MAX_POLICY_VERSIONS}. The default version is the one in force; make an older one the default to roll back.` }),
      table(['Version', 'Created', 'By', ''], iam.versions.map((v) => h('tr', {},
        h('td', {}, h('strong', { text: v.version, style: 'font-weight:500' }), v.isDefault ? [' ', badge('Default', 'ok')] : null),
        h('td', { text: when(v.createdAt) }), h('td', { class: 'adm-muted', text: v.createdBy ?? '' }),
        h('td', {}, h('div', { class: 'row-actions' },
          btn('View', { small: true, onclick: () => dialog({ title: `${p.name} ${v.version}`, cancel: 'Close', body: [h('pre', { class: 'adm-json', text: prettyPolicy(v.document) })], onSubmit: () => {} }) }),
          customer && !v.isDefault ? accessAction('identity:SetDefaultPolicyVersion', 'Set as default', { small: true, onclick: () => act(() => state.client.setDefaultPolicyVersion(p.id, v.version), `${v.version} is in force now.`) }) : null,
          customer && !v.isDefault ? accessAction('identity:DeletePolicyVersion', 'Delete', { small: true, kind: 'ghost-danger', onclick: () => confirmDialog(`${p.name} ${v.version}`, 'version', () => act(() => state.client.deletePolicyVersion(p.id, v.version), `${v.version} is deleted.`)) }) : null))))))];
  } else if (tab === 'entities') {
    body = [card({ title: 'Entities attached' }, iam.entities.length
      ? table(['Name', 'Type', 'Used as'], iam.entities.map((e) => {
        const href = e.principal ? detailHref(e.principal.type, e.principal.id) : '#guardrails';
        return row(href.slice(1), [h('a', { href, text: e.name }), e.principal ? PRINCIPAL_NOUNS[e.principal.type] : 'Place', e.target ? [e.as, ' on ', srnCode(e.target)] : e.as], { href });
      }))
      : empty({ icon: 'users', title: 'Not attached', text: 'Attach it from a user, group or token\'s Permissions tab, or as a guardrail.', bare: true }))];
  } else {
    body = [card({ title: `Policy document (${p.defaultVersion}, the default)`, actions: customer ? [iam.versions ? accessAction('identity:CreatePolicyVersion', 'Edit', { icon: 'pencil', onclick: () => versionDialog(p, iam.versions) }) : null] : [badge('Spaceweave managed', 'info')] },
      h('pre', { class: 'adm-json', text: prettyPolicy(p.document) })),
    card({ title: 'Summary' }, h('dl', { class: 'adm-facts' },
      [['Type', POLICY_TYPES[p.type]], ['Used as', POLICY_KINDS[p.kind]], ['Description', p.description || '—'], ['Updated', when(p.updatedAt)]]
        .map(([k, v]) => h('div', {}, h('dt', { text: k }), h('dd', { text: v })))))];
  }
  return {
    title: p.name, srn: p.srn, crumbs: [['Policies', '#policies']], tabs, tab, body,
    actions: customer && may(state.me, 'identity:DeletePolicy') ? [moreMenu([{ label: 'Delete policy', icon: 'trash', danger: true, onclick: () => confirmDialog(p.name, 'policy', async () => {
      if (await run(() => state.client.deletePolicy(p.id), `${p.name} is deleted.`)) go('policies');
    }, p.attachmentCount ? `${p.name} is attached to ${plural(p.attachmentCount, 'entity').replace('entitys', 'entities')}. Detach it first.` : null) }])] : [],
  };
}

function versionDialog(p, versions) {
  const editor = policyEditor(prettyPolicy(p.document), p.kind);
  const full = versions.length >= MAX_POLICY_VERSIONS;
  dialog({
    title: `Edit ${p.name}`, submit: 'Save as new version',
    body: [full ? h('p', { class: 'adm-problems', text: `${p.name} has ${MAX_POLICY_VERSIONS} versions, the most it may keep. Delete one that isn't the default first.` }) : null,
      editor.el,
      h('label', { class: 'adm-check' }, h('input', { type: 'checkbox', name: 'setAsDefault', checked: true }),
        h('span', {}, 'Set as the default version', h('small', { text: 'It is in force for everyone the policy is attached to as soon as it is saved.' })))],
    onSubmit: async (v) => {
      const syntax = jsonProblem(v.document);
      if (syntax) return [syntax];
      const made = await sendDocument(() => state.client.createPolicyVersion(p.id, v.document, v.setAsDefault === 'on'), `${p.name} is saved.`);
      if (Array.isArray(made)) return made;
      if (!made) return false;
      await loadSection();
      render();
      return [];
    },
  });
}

// Guardrails

function guardrailsPage() {
  const list = state.iam.guardrails ?? [];
  const canAttach = may(state.me, 'identity:AttachGuardrail') && state.iam.policies !== null;
  const scopeNames = new Map((state.places?.sites ?? []).map((site) => [site.srn, site.name]));
  const tableRows = list.length
    ? table(['Policy', 'Scope', 'Attached', ''], list.map((g) => h('tr', {},
      h('td', {}, policyLink(g.policyId)),
      h('td', {}, h('div', { class: 'adm-name' }, h('div', {},
        h('strong', { text: scopeNames.get(g.target) ?? g.targetName }), h('span', { class: 'sub' }, srnCode(g.target))))),
      h('td', { text: when(g.attachedAt) }),
      h('td', {}, h('div', { class: 'row-actions' }, accessAction('identity:DetachGuardrail', 'Detach', {
        small: true, kind: 'ghost-danger', onclick: () => confirmDialog(g.policyId, 'guardrail',
          () => run(() => state.client.detachGuardrail(g.policyId, g.target), `${g.policyId} is detached.`),
          null, `Requests at ${scopeNames.get(g.target) ?? g.targetName} are no longer limited by it.`, 'Detach'),
      }))))))
    : empty({ icon: 'lock', title: 'No guardrails attached', text: 'Attach a guardrail to limit access across the organisation or at a site.', bare: true });
  return {
    title: 'Guardrails',
    actions: [canAttach ? btn('Attach guardrail', { kind: 'primary', icon: 'plus', onclick: guardrailDialog }) : null],
    body: [
      may(state.me, 'identity:AttachGuardrail') && !canAttach
        ? h('p', { class: 'access-notice', role: 'status', text: 'The policy list is unavailable. Reload this page to attach a guardrail.' }) : null,
      accessUI.results({ label: 'Guardrail attachments', count: plural(list.length, 'guardrail'), body: tableRows }),
    ],
  };
}

function guardrailDialog() {
  const policies = (state.iam.policies ?? []).filter((p) => p.kind === 'guardrail');
  const org = state.places?.organisation;
  const targets = [[org?.srn ?? 'srn:spaceweave:places::organisation', `Organisation${org ? ` (${org.name})` : ''}`],
    ...(state.places?.sites ?? []).map((s) => [s.srn, `Site ${s.name}`])];
  dialog({
    title: 'Attach guardrail', submit: 'Attach guardrail',
    body: [policies.length ? null : h('p', { class: 'adm-problems', text: 'Create a policy used as a guardrail first.' }),
      field('Guardrail policy', h('select', { name: 'policy', class: 'adm-select' }, policies.map((p) => h('option', { value: p.id, text: `${p.name} (${POLICY_TYPES[p.type]})` })))),
      field('Attach to', h('select', { name: 'target', class: 'adm-select' }, targets.map(([v, t]) => h('option', { value: v, text: t }))),
        { hint: 'At a site, it limits requests on the site and everything in it.' })],
    onSubmit: async (v) => {
      if (!v.policy) return ['choose a guardrail policy'];
      return (await run(() => state.client.attachGuardrail(v.policy, v.target), 'The guardrail is attached.')) ? [] : false;
    },
  });
}

// The policy simulator

function simulatorPage() {
  const iam = state.iam;
  const a = state.access;
  const last = iam.simInput ?? { principal: '', actions: 'floorplans:*', resources: '', currentTime: '', authMethod: '' };
  const option = (value, text) => h('option', { value, text, selected: last.principal === value ? true : null });
  const principals = h('select', { name: 'principal', class: 'adm-select', required: true },
    h('option', { value: '', text: 'Choose…' }),
    h('optgroup', { label: 'Users' }, (a.simulatorUsers?.users ?? []).map((u) => option(`user:${u.id}`, `${u.name} (${u.email})`))),
    h('optgroup', { label: 'User groups' }, (a.roles?.groups ?? []).map((r) => option(`group:${r.id}`, r.name))),
    h('optgroup', { label: 'Application tokens' }, (a.tokens ?? []).map((t) => option(`token:${t.id}`, t.name))));
  const area = (name, value, placeholder) => {
    const el = h('textarea', { name, class: 'adm-textarea', placeholder, spellcheck: 'false' });
    el.value = value;
    return el;
  };
  const problems = h('ul', { class: 'adm-problems', role: 'alert' });
  const form = h('form', { class: 'adm-card', novalidate: true },
    h('header', { class: 'adm-card-head' }, h('h2', { text: 'Request' })),
    h('div', { class: 'adm-card-body adm-form' },
      field('Principal', principals),
      h('div', { class: 'adm-sim' },
        field('Actions', area('actions', last.actions, 'floorplans:ApproveFloorPlan\nplaces:*'), { hint: 'One per line; * and wildcards expand to the catalogue\'s actions.' }),
        field('Resources', area('resources', last.resources, 'srn:spaceweave:floorplans::site/…/plan/…'), { optional: true, hint: 'SRNs, one per line; * when left empty.' })),
      h('div', { class: 'adm-sim' },
        field('Current time (sw:CurrentTime)', input('currentTime', last.currentTime, { type: 'datetime-local' }), { optional: true, hint: 'Now when left empty.' }),
        field('Sign-in method (sw:AuthMethod)', h('select', { name: 'authMethod', class: 'adm-select' },
          [['', 'As the principal signs in'], ['session', 'session'], ['token', 'token'], ['anonymous', 'anonymous']].map(([v, t]) => h('option', { value: v, text: t, selected: last.authMethod === v ? true : null })))))
      , problems),
    h('footer', { class: 'adm-card-foot' }, btn('Run simulation', { kind: 'primary', type: 'submit', icon: 'check' })));
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const v = Object.fromEntries(new FormData(form));
    iam.simInput = v;
    const input = simulationInput({ ...v, principal: v.principal || '' });
    const found = checkSimulation({ principal: v.principal, actions: input.actions });
    problems.replaceChildren(...found.map((p) => h('li', { text: p[0].toUpperCase() + p.slice(1) })));
    if (found.length) return;
    try {
      iam.simulation = await api.simulate(input);
    } catch (err) {
      const list = err.body?.problems ?? [explain(err).message];
      problems.replaceChildren(...list.map((p) => h('li', { text: p })));
      return;
    }
    render();
  });
  const sim = iam.simulation;
  return {
    title: 'Policy simulator',
    body: [h('p', { class: 'adm-muted adm-lead', text: 'Decide requests as a principal would make them, with every policy that applies: its own and its groups\', its boundary, and the guardrails. Nothing is changed. Each answer names the statement that decided it, and shows the Cedar it compiled to.' }),
      form,
      sim ? card({ title: 'Results' }, table(['Action', 'Resource', 'Decision', 'Decided by'], sim.results.map((r) => {
        const o = OUTCOMES[r.decision.outcome] ?? { label: r.decision.outcome, tone: '' };
        return h('tr', {},
          h('td', {}, h('code', { text: r.action })), h('td', {}, srnCode(r.resource)), h('td', {}, badge(o.label, o.tone)),
          h('td', {}, r.decision.reasons.length ? h('ul', { class: 'adm-reasons' }, r.decision.reasons.map((x) => h('li', { text: reasonText(x) })))
            : h('span', { class: 'adm-muted', text: 'No statement allows it' }),
          sim.cedar?.[r.action] ? h('details', { class: 'adm-cedar' }, h('summary', { text: 'Cedar' }), h('pre', { class: 'adm-json', text: sim.cedar[r.action] })) : null));
      }))) : null],
  };
}

// The actions reference, as the Service Authorization Reference has it

function actionsPage() {
  const iam = state.iam;
  const f = iam.actionFilters;
  const all = iam.catalogue ?? [];
  const list = filterActions(all, f);
  const select = (key, label, options) => h('select', { class: 'adm-select', 'aria-label': label, onchange: (e) => { f[key] = e.target.value; render(); } },
    [['', label], ...options.map((o) => [o, o])].map(([v, t]) => h('option', { value: v, text: t, selected: f[key] === v ? true : null })));
  const search = h('label', { class: 'adm-search-box adm-header-search' }, icon('search', { size: 16 }),
    h('input', { type: 'search', placeholder: 'Filter actions', value: f.query, 'aria-label': 'Filter actions', onchange: (e) => { f.query = e.target.value; render(); } }));
  return {
    title: 'Actions reference',
    actions: [search, select('service', 'All services', servicesOf(all)), select('level', 'All access levels', ['List', 'Read', 'Write', 'Permissions management'])],
    body: [h('p', { class: 'adm-muted adm-lead' }, 'Every action a policy can name, as service:Operation, with its access level and the resources it applies to. A policy\'s Action may use * wildcards, such as ', h('code', { text: 'floorplans:Get*' }), '; condition keys are sw:CurrentTime, sw:PrincipalType, sw:AuthMethod, sw:PrincipalSrn, sw:PrincipalGroups and sw:SecureTransport.'),
      card({ title: `${list.length} of ${all.length} actions` }, table(['Action', 'Access level', 'Resource types', 'Description'], list.map((a) => h('tr', {},
        h('td', {}, h('code', { text: a.action })), h('td', { text: a.accessLevel }), h('td', {}, chips(a.resourceTypes)), h('td', { class: 'adm-muted', text: a.description })))))],
  };
}

function nothingPage() {
  return {
    title: 'Administration',
    body: [card({}, empty({
      icon: 'lock', title: 'Nothing here for you yet',
      text: 'None of your policies allows managing places or access. An administrator can attach one that does.',
      actions: [linkBtn('Open floor plans', './', 'external')], bare: true,
    }))],
  };
}

// ---- start

start();
