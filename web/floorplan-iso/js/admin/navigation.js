import { detailOf, DETAIL_PAGES, searchPlaces, sectionsFor } from './model.js';

const ACCESS = [
  ['Identity', [
    ['users', 'People', 'users'], ['groups', 'User groups', 'shield'], ['api-tokens', 'Application tokens', 'key'],
  ]],
  ['Permissions', [
    ['policies', 'Policies', 'doc'], ['guardrails', 'Guardrails', 'lock'],
  ]],
  ['Authentication', [
    ['sso', 'Single sign-on', 'signIn'], ['sign-in', 'Sign-in settings', 'lock'],
  ]],
  ['Activity', [['audit', 'Audit log', 'history']]],
];

export const accessSection = (id) => {
  const detail = detailOf(id);
  return detail ? DETAIL_PAGES[detail.kind] : id;
};

export const isAccessSection = (id) => ACCESS.some(([, pages]) => pages.some(([page]) => page === accessSection(id)));
export const isManagedSection = (id) => isAccessSection(id) || ['tokens', 'webhooks'].includes(accessSection(id));

export function accessGroups(me) {
  const allowed = new Set(sectionsFor(me));
  return ACCESS.map(([label, pages]) => [label, pages.filter(([id]) => allowed.has(id))]).filter(([, pages]) => pages.length);
}

export const accessHome = (me) => accessGroups(me)[0]?.[1][0][0];

export const accessLabel = (id) => ACCESS.flatMap(([, pages]) => pages).find(([page]) => page === accessSection(id))?.[1]
  ?? (accessSection(id) === 'webhooks' ? 'Event subscriptions' : 'Personal tokens');

export function searchAdmin(me, index, query) {
  const q = query.trim().toLowerCase();
  if (!q) return [];
  const allowed = new Set(sectionsFor(me));
  const access = accessGroups(me).flatMap(([, pages]) => pages);
  const tools = allowed.has('simulator') || allowed.has('organisation');
  const destinations = [
    ['overview', 'Dashboard', 'overview', 'Administration'],
    ['plans', 'Floor plans', 'plans', 'Workplace'],
    ...access.map(([id, name, icon]) => [id, name, icon, 'Access management']),
    ['webhooks', 'Event subscriptions', 'send', 'Integrations'],
    ['organisation', 'Organisation', 'organisation', 'Settings'],
    ['tokens', 'Personal tokens', 'key', 'Account'],
    ...(tools ? [['simulator', 'Policy simulator', 'check', 'Tools'], ['actions', 'Actions reference', 'info', 'Tools']] : []),
  ].filter(([id, label, , context]) => allowed.has(id) && `${label} ${context}`.toLowerCase().includes(q))
    .map(([id, name, icon, path]) => ({ id, name, icon, path }));
  const places = allowed.has('places') ? searchPlaces(index, q).map((place) => ({ ...place, icon: place.kind })) : [];
  return [...destinations, ...places].slice(0, 12);
}

export function drawAdminNav(nav, state, { h, icon, createSite, may, routeHash }) {
  const { id } = state.route;
  const allowed = new Set(sectionsFor(state.me));
  const active = accessSection(id);
  const focused = nav.contains(document.activeElement) ? document.activeElement.dataset.navKey : '';
  const scroll = nav.scrollTop;
  const item = (target, label, symbol, options = {}) => h('a', {
    class: 'adm-nav-item', href: routeHash(target), 'data-nav-key': target,
    'aria-current': (options.selected ?? id === target) ? 'page' : null,
  }, icon(symbol, { size: 18 }), h('span', {}, label, options.caption ? h('small', { text: options.caption }) : null));
  const leaf = (record, kind, children = []) => h('li', {}, item(record.id, record.name, kind),
    children.length ? h('ul', {}, children) : null);
  const tree = h('ul', { class: 'adm-tree' },
    (state.places?.sites ?? []).map((site) => leaf(site, 'site',
      (site.buildings ?? []).map((building) => leaf(building, 'building',
        (building.floors ?? []).map((floor) => leaf(floor, 'floor')))))),
    createSite && may(state.me, 'places:CreateSite') ? h('li', {}, h('button', {
      type: 'button', class: 'adm-nav-item', 'data-nav-key': 'create-site', onclick: createSite,
    }, icon('plus', { size: 15 }), 'Create site')) : null);

  const inPlaces = state.index.has(id) && id !== state.places?.organisation.id;
  const inWorkplace = inPlaces || id === 'plans';
  const inTools = id === 'simulator' || id === 'actions';
  const firstAccess = accessHome(state.me);
  const group = (label, key, symbol, selected, children) => h('details', {
    class: 'adm-nav-disclosure', open: state.navOpen[key] || selected, 'data-active': selected ? 'true' : null,
    ontoggle: (event) => { if (event.currentTarget.isConnected) state.navOpen[key] = event.currentTarget.open; },
  }, h('summary', { class: 'adm-nav-item', 'data-nav-key': key }, icon(symbol, { size: 18 }), label, icon('chevronDown', { size: 15 })),
  h('div', { class: 'adm-nav-children' }, children));

  nav.replaceChildren(...[
    item('overview', 'Dashboard', 'overview'),
    (allowed.has('places') || allowed.has('plans')) && group('Workplace', 'workplace', 'places', inWorkplace, [
      allowed.has('plans') ? item('plans', 'Floor plans', 'plans') : null,
      allowed.has('places') ? group('Places', 'places', 'site', inPlaces, tree) : null,
    ]),
    firstAccess && item(firstAccess, 'Access management', 'shield', { selected: isAccessSection(id) }),
    allowed.has('webhooks') && item('webhooks', 'Integrations', 'send', { selected: active === 'webhooks', caption: 'Event subscriptions' }),
    allowed.has('organisation') && item('organisation', 'Organisation', 'organisation'),
    (allowed.has('simulator') || allowed.has('organisation')) && group('Tools', 'tools', 'settings', inTools, [
      allowed.has('simulator') ? item('simulator', 'Policy simulator', 'check') : null,
      item('actions', 'Actions reference', 'info'),
    ]),
  ].filter(Boolean));
  nav.scrollTop = scroll;
  if (focused) [...nav.querySelectorAll('[data-nav-key]')].find((el) => el.dataset.navKey === focused)?.focus({ preventScroll: true });
}
