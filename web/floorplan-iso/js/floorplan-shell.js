import { PLAN_ACTIONS } from './account.js';
import { createAdminClient } from './admin/client.js';
import { icon } from './admin/icons.js';
import { indexPlaces, floorsOfPlans, may, revisions, routeHash, sectionsFor, trail } from './admin/model.js';
import { drawAdminNav } from './admin/navigation.js';
import { statusLabel } from './workspace.js';

const id = (name) => document.getElementById(name);
const catalogue = '/admin.html#plans';
const adminPage = (target) => '/admin.html' + routeHash(target);
const modelLink = (plan) => `/?plan=${encodeURIComponent(plan)}`;
const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' });

function h(tag, attrs = {}, ...children) {
  const element = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs)) {
    if (value == null || value === false) continue;
    if (key.startsWith('on')) element.addEventListener(key.slice(2), value);
    else if (key === 'text') element.textContent = value;
    else element.setAttribute(key, value === true ? '' : value);
  }
  element.append(...children.flat(Infinity).filter((child) => child != null && child !== false));
  return element;
}

export function canReviewFloorPlan(person, entry, permissions) {
  if (!entry.generated) return may(person, 'floorplans:UploadFloorPlan');
  return PLAN_ACTIONS.some((action) => permissions?.includes(action));
}

export function visibleFloorRevisions(floor, plans, opened) {
  if (!floor) return [opened];
  return revisions(floor, plans)
    .filter(({ entry }) => entry)
    .sort((a, b) => String(b.assignedAt ?? '').localeCompare(String(a.assignedAt ?? '')))
    .map(({ entry }) => entry);
}

export function createFloorplanShell(person, { selectMode, fit }) {
  const shell = document.body;
  const canBrowse = sectionsFor(person).includes('plans');
  const navState = { me: person, places: null, index: new Map(), route: { id: 'plans' }, navOpen: {} };
  let placements = new Map();
  let current;
  let knownPlans = [];
  let mayReview = false;
  let inspectorOpen = true;

  shell.classList.add('admin', 'admin-floorplans', 'floor-workspace');
  const brand = id('workbench-brand');
  id('workbench-side-head').append(brand, id('appearance-open').parentElement);
  const tagline = brand.querySelector('p');
  tagline.textContent = 'Workplace';
  tagline.hidden = false;
  id('workbench-side-foot').append(id('account'));
  id('account-open').append(h('span', { class: 'adm-account-text' },
    h('strong', { text: person.name }), h('small', { text: person.email ?? '' })), icon('chevronRight', { size: 16 }));
  id('workbench-title').after(id('plan-status'));
  for (const name of ['workbench-side', 'workbench-menu', 'workbench-heading', 'workbench-model-head', 'workbench-skip']) id(name).hidden = false;
  id('workbench-search').hidden = !canBrowse;
  id('tab-review').hidden = true;
  id('workbench-search-icon').replaceWith(icon('search', { size: 16 }));
  id('workbench-menu').prepend(icon('menu', { size: 16 }));
  id('workbench-inspector-toggle').prepend(icon('settings', { size: 15 }));
  const approve = id('approve');
  approve.classList.add('adm-btn', 'adm-btn-primary');
  approve.classList.remove('primary');
  approve.textContent = 'Approve plan';
  const request = id('send-back');
  request.classList.add('adm-btn');
  id('workbench-review-controls').append(approve, request);
  id('workbench-review-action').addEventListener('click', () => {
    selectMode('review');
    id('tab-review').focus();
  });

  function menu(open) {
    shell.dataset.floorMenuOpen = String(open);
    id('workbench-menu').setAttribute('aria-expanded', String(open));
  }
  menu(false);
  id('workbench-menu').addEventListener('click', () => menu(shell.dataset.floorMenuOpen !== 'true'));
  id('workbench-search').addEventListener('submit', (event) => {
    event.preventDefault();
    const search = new URLSearchParams(new FormData(event.currentTarget));
    location.assign(`/admin.html?${search}#plans`);
  });
  document.addEventListener('keydown', (event) => {
    if (!canBrowse || document.querySelector('dialog[open]')) return;
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
      event.preventDefault();
      menu(true);
      id('workbench-search').elements.q.focus();
    }
  });
  id('workbench-skip').addEventListener('click', (event) => {
    event.preventDefault();
    id('workbench-title').focus();
  });
  id('workbench-inspector-toggle').addEventListener('click', () => {
    inspectorOpen = !inspectorOpen;
    mode(shell.dataset.workspace);
  });

  const drawNav = () => drawAdminNav(id('workbench-nav'), navState, { h, icon, may, routeHash: adminPage });
  drawNav();
  if (may(person, 'places:ListSites')) {
    createAdminClient().places().then((places) => {
      navState.places = places;
      navState.index = indexPlaces(places);
      placements = floorsOfPlans(navState.index);
      drawNav();
      if (current) drawPlan();
    }).catch(() => {});
  }

  function drawPlan() {
    const floor = placements.get(current.id);
    const path = floor ? trail(navState.index, floor.id).slice(1) : [];
    id('workbench-title').textContent = current.name;
    const breadcrumb = [h('span', { text: 'Workplace' }), canBrowse ? h('a', { href: catalogue, text: 'Floor plans' }) : h('span', { text: 'Floor plans' })];
    breadcrumb.push(h('span', { text: current.name, 'aria-current': 'page' }));
    id('workbench-crumbs').replaceChildren(...breadcrumb.flatMap((part, i) => i ? [icon('chevronRight', { size: 12 }), part] : [part]));
    const location = id('workbench-location');
    location.hidden = !path.length;
    location.replaceChildren(...path.flatMap((node, i) => [
      i ? ' / ' : '',
      h('a', { href: adminPage(node.record.id), text: node.record.name }),
    ]), ...(floor?.current === current.id ? [' · Current plan'] : []));

    if (shell.dataset.workspace === 'revisions') drawRevisions(floor);
    id('workbench-review-action').hidden = !(mayReview && current.status === 'draft' && shell.dataset.workspace === 'view');
  }

  function drawRevisions(floor) {
    const panel = id('revisions-panel');
    const rows = visibleFloorRevisions(floor, knownPlans, current);
    panel.replaceChildren(h('div', { class: 'floor-revisions-card' },
      h('h2', { text: floor ? `Floor ${floor.name} revisions` : 'Floor plan revision' }),
      h('div', { class: 'floor-revisions-table' }, h('table', { class: 'adm-table' },
        h('thead', {}, h('tr', {}, ['Floor plan', 'Status', 'Imported'].map((label) => h('th', { scope: 'col', text: label })))),
        h('tbody', {}, rows.map((entry) => h('tr', {},
          h('td', {}, entry.id === current.id ? h('strong', { text: entry.name }) : h('a', { href: modelLink(entry.id), text: entry.name }),
            entry.id === floor?.current ? h('small', { class: 'sub', text: 'Current plan' }) : null),
          h('td', { text: statusLabel(entry) }),
          h('td', { text: entry.createdAt ? date.format(new Date(entry.createdAt)) : '—' }))))))));
  }

  function mode(value) {
    const expanded = value === 'review' || inspectorOpen;
    id('workbench-inspector').hidden = !expanded;
    shell.classList.toggle('floor-no-inspector', !expanded);
    id('workbench-inspector-toggle').setAttribute('aria-expanded', String(inspectorOpen));
    id('workbench-inspector-toggle').hidden = value !== 'view';
    id('workbench-review-controls').hidden = value !== 'review';
    id('workbench-model-title').textContent = value === 'review' ? 'Model and source' : 'Floor plan model';
    if (current) drawPlan();
    requestAnimationFrame(fit);
  }

  return {
    setPlan(entry, plans, actions) {
      current = entry;
      knownPlans = plans;
      mayReview = canReviewFloorPlan(person, entry, actions);
      id('tab-review').hidden = !mayReview;
      id('tab-revisions').hidden = !(entry.generated && canBrowse);
      drawPlan();
    },
    mode,
  };
}
