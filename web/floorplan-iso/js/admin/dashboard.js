import { icon } from './icons.js';

const CARDS = {
  needsAttention: { title: 'Needs attention', icon: 'info', tone: 'violet', buckets: {
    reviewPlans: ['Ready for review', 'violet'], failedPlans: ['Failed plans', 'danger'],
    floorsWithoutCurrentPlan: ['Floors without a current plan', 'amber'], unassignedPlans: ['Unassigned plans', 'blue'],
  } },
  workplaceCoverage: { title: 'Workplace coverage', icon: 'places', tone: 'blue', buckets: {
    sites: ['Sites', 'blue'], buildings: ['Buildings', 'blue'], floors: ['Floors', 'blue'],
  } },
  floorPlanStatus: { title: 'Floor plan status', icon: 'plans', tone: 'blue', buckets: {
    approved: ['Approved', 'positive'], review: ['Ready for review', 'violet'], working: ['In progress', 'blue'],
    failed: ['Failed', 'danger'], other: ['Other', 'neutral'],
  } },
  peopleAccess: { title: 'People and access', icon: 'users', tone: 'violet', buckets: {
    active: ['Active accounts', 'violet'], invited: ['Invited', 'blue'], disabled: ['Disabled', 'neutral'],
    groups: ['User groups', 'blue'], policies: ['Policies', 'neutral'],
  } },
  auditActivity: { title: 'Recent audit activity', icon: 'history', tone: 'violet', buckets: {
    recent: ['Recent activity', 'violet'],
  } },
};

const RESOURCE_LABELS = { site: 'Site', building: 'Building', floor: 'Floor', plan: 'Floor plan', user: 'User', group: 'User group', policy: 'Policy' };
const RESOURCE_ICONS = { site: 'site', building: 'building', floor: 'floor', plan: 'plans', user: 'users', group: 'shield', policy: 'doc' };
const numbers = new Intl.NumberFormat();
const dates = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
const time = (value) => {
  const date = new Date(value);
  return value && Number.isFinite(date.getTime()) ? dates.format(date) : '';
};

export function changeDashboardColumns(layout, columns) {
  if (columns === layout.columns) return layout;
  const cards = layout.columns === 2
    ? [1, 2].flatMap((column) => layout.cards.filter((card) => card.column === column)).map((card) => ({ ...card, column: 1 }))
    : layout.cards.map((card, i) => ({ ...card, column: i < Math.ceil(layout.cards.length / 2) ? 1 : 2 }));
  return { columns, cards };
}

// Both a drop target and the keyboard controls use the same insertion order.
export function moveDashboardCard(cards, cardId, column, beforeId) {
  const moving = cards.find((card) => card.cardId === cardId);
  if (!moving || beforeId === cardId) return cards;
  const next = cards.filter((card) => card.cardId !== cardId);
  const before = next.findIndex((card) => card.column === column && card.cardId === beforeId);
  next.splice(before < 0 ? next.length : before, 0, { ...moving, column });
  return next;
}

export function dashboardColumns(snapshot, layout) {
  const cards = new Map(snapshot.cards.filter(({ id }) => Object.hasOwn(CARDS, id)).map((card) => [card.id, card]));
  const saved = layout?.cards ?? [];
  const positions = new Map(saved.map((card) => [card.cardId, card]));
  const fallback = Object.keys(CARDS).flatMap((id, i) =>
    cards.has(id) && !positions.has(id) ? [{ cardId: id, column: layout?.columns === 1 || i < 3 ? 1 : 2, visible: true }] : []);
  return Array.from({ length: layout?.columns ?? 2 }, (_, i) =>
    [...saved, ...fallback].filter((p) => p.visible && p.column === i + 1 && cards.has(p.cardId)).map((p) => cards.get(p.cardId)));
}

export function createDashboard({ client, h, btn, linkFor, notify }) {
  let snapshot;
  let loadError = '';
  let site = '';
  let snapshotRequest = 0;
  let loading = false;
  let pendingSite;
  let view;
  let viewError = '';
  let viewRequest = 0;
  let gettingView = false;
  let drawer;
  let trigger;
  let dragged;
  const errorText = (error, fallback) => error.status === 429 ? 'Too many requests. Try again shortly.' : fallback;
  const toolbar = h('div', { class: 'dash-toolbar' });
  const board = h('div', { class: 'dash-board' });
  const panel = h('dialog', { class: 'dash-drawer', 'aria-labelledby': 'dash-drawer-title' });
  const root = h('div', { class: 'dash-root' }, toolbar, board, panel);

  function restoreFocus(container, key) {
    if (key) [...container.querySelectorAll('[data-focus]')].find((el) => el.dataset.focus === key)?.focus({ preventScroll: true });
  }

  panel.addEventListener('cancel', (event) => { if (drawer?.saving) event.preventDefault(); });
  panel.addEventListener('close', () => {
    if (panel.open) return;
    dragged = null;
    drawer = null;
    restoreFocus(root, trigger);
    trigger = null;
  });

  const layoutOf = ({ columns, cards }) => ({ columns, cards: cards.map((card) => ({ ...card })) });
  const selectedSite = () => snapshot?.siteChoices.find((candidate) => candidate.id === site)?.name ?? 'All permitted sites';

  async function loadSnapshot() {
    if (loading && pendingSite === site) return;
    const request = ++snapshotRequest;
    const requestedSite = site;
    pendingSite = requestedSite;
    loading = true;
    loadError = '';
    render();
    try {
      const response = await client.dashboard(requestedSite);
      if (request !== snapshotRequest) return;
      snapshot = response;
    } catch (error) {
      if (request !== snapshotRequest) return;
      if (error.status === 404 && requestedSite) {
        snapshot = null;
        site = '';
        notify('That site is no longer available. Showing all permitted sites.');
        return loadSnapshot();
      }
      snapshot = null;
      loadError = errorText(error, 'Dashboard data is temporarily unavailable.');
    } finally {
      if (request === snapshotRequest) {
        loading = false;
        render();
      }
    }
  }

  async function loadView() {
    const request = ++viewRequest;
    gettingView = true;
    viewError = '';
    render();
    try {
      const response = await client.dashboardView();
      if (request !== viewRequest) return;
      view = response;
    } catch (error) {
      if (request !== viewRequest) return;
      viewError = errorText(error, 'Your saved view could not be loaded.');
    } finally {
      if (request === viewRequest) {
        gettingView = false;
        render();
      }
    }
  }

  function activate() {
    void loadSnapshot();
    void loadView();
  }

  function focusButton(label, options, key) {
    const button = btn(label, options);
    button.dataset.focus = key;
    return button;
  }

  function renderToolbar() {
    const focus = toolbar.contains(document.activeElement) && document.activeElement.dataset.focus;
    const select = h('select', { id: 'dash-site', 'data-focus': 'site', onchange: (event) => {
      site = event.target.value;
      void loadSnapshot();
    } },
      h('option', { value: '', selected: !site }, 'All permitted sites'),
      (snapshot?.siteChoices ?? []).map(({ id, name }) => h('option', { value: id, selected: id === site }, name)));
    toolbar.replaceChildren(
      h('div', { class: 'dash-scope' },
        h('label', { for: 'dash-site' }, 'Site'),
        h('div', { class: 'dash-select' }, icon('site', { size: 17 }), select, icon('chevronDown', { size: 16 }))),
      h('div', { class: 'dash-toolbar-actions' },
        h('span', { class: 'dash-update', role: 'status', text: loading ? 'Updating…' : snapshot?.asOf ? `Updated ${time(snapshot.asOf)}` : '' }),
        focusButton('Refresh', { icon: 'refresh', onclick: () => { void loadSnapshot(); if (viewError) void loadView(); } }, 'refresh'),
        focusButton('Manage view', { kind: 'primary', icon: 'settings', disabled: gettingView, onclick: openManage }, 'manage')));
    restoreFocus(toolbar, focus);
  }

  function render() {
    const focus = board.contains(document.activeElement) && document.activeElement.dataset.focus;
    renderToolbar();
    board.setAttribute('aria-busy', String(loading));
    if (loading) {
      const columns = view?.columns ?? 2;
      board.replaceChildren(h('div', { class: 'dash-columns', 'data-columns': columns, 'aria-hidden': 'true' },
        Array.from({ length: columns }, () => h('div', { class: 'dash-placeholder' }))));
      return;
    }
    if (!snapshot) {
      board.replaceChildren(message('info', loadError || 'Loading dashboard…', null,
        loadError ? btn('Try again', { onclick: loadSnapshot }) : null));
      return;
    }
    const columns = dashboardColumns(snapshot, view);
    const visible = columns.some((column) => column.length);
    board.replaceChildren(...[
      viewError ? h('div', { class: 'dash-notice' }, h('span', { text: viewError }), btn('Reload view', { onclick: loadView })) : null,
      visible ? h('div', { class: 'dash-columns', 'data-columns': columns.length },
        columns.map((column) => h('div', { class: 'dash-column' }, column.map(renderCard))))
        : snapshot.cards.length ? message('overview', 'All cards are hidden', 'Change your view to show your dashboard cards.',
          btn('Manage view', { onclick: openManage }))
          : message('lock', 'No dashboard cards for this scope', site
            ? 'Choose another site to see the cards available there.'
            : 'Cards appear when your administrative responsibilities give you access.'),
    ].filter(Boolean));
    restoreFocus(board, focus);
  }

  function message(name, title, detail, action) {
    return h('div', { class: 'dash-message', role: 'status' },
      h('span', { class: 'dash-card-icon' }, icon(name, { size: 19 })),
      h('strong', { text: title }), detail ? h('p', { text: detail }) : null, action);
  }

  function renderCard(card) {
    const meta = CARDS[card.id];
    const audit = card.id === 'auditActivity';
    const emptyAttention = card.id === 'needsAttention' && card.buckets.every((bucket) => bucket.count === 0);
    return h('section', { class: 'dash-card', 'data-tone': meta.tone, 'aria-labelledby': `dash-card-${card.id}` },
      h('header', { class: 'dash-card-head' },
        h('span', { class: 'dash-card-icon' }, icon(meta.icon, { size: 18 })),
        h('h2', { id: `dash-card-${card.id}`, text: meta.title }),
        card.scope === 'organisationWide' ? h('span', { class: 'dash-tag', text: 'Organisation-wide' }) : null),
      card.status === 'unavailable' ? message('info', 'Temporarily unavailable', null, btn('Retry dashboard', { onclick: loadSnapshot }))
        : audit ? renderAudit(card)
          : h('div', { class: 'dash-card-body' },
            emptyAttention ? h('div', { class: 'dash-clear' }, icon('check', { size: 17 }), 'No items need your attention.') : null,
            h('div', { class: 'dash-tiles' }, card.buckets.map((bucket) => {
              const [title, tone] = meta.buckets[bucket.id] ?? [bucket.id, 'neutral'];
              const key = `${card.id}-${bucket.id}`;
              return h('button', { type: 'button', class: 'dash-tile', 'data-tone': tone, 'data-focus': key,
                onclick: () => openItems(card, bucket, title, key) },
                h('span', { class: 'dash-tile-label' }, h('span', { class: 'dash-dot' }), title),
                h('strong', { text: numbers.format(bucket.count) }),
                icon('chevronRight', { size: 16 }));
            }))));
  }

  function renderAudit(card) {
    const bucket = card.buckets.find(({ id }) => id === 'recent');
    if (!bucket) return null;
    return h('div', { class: 'dash-card-body' },
      bucket.preview?.length ? h('ul', { class: 'dash-items dash-preview' }, bucket.preview.map(renderItem))
        : message('history', 'No recent audit activity'),
      bucket.count ? focusButton('View activity', { icon: 'history', onclick: () => openItems(card, bucket, 'Audit activity', 'audit-items') }, 'audit-items') : null);
  }

  function renderItem(row) {
    const audit = row.auditEvent;
    if (audit) return h('li', { class: 'dash-item' }, h('span', { class: 'dash-item-icon' }, icon('history', { size: 16 })),
      h('div', {}, h('strong', { text: audit.summary }), h('small', { text: audit.area })),
      h('time', { datetime: audit.at, text: time(audit.at) }));
    const resource = row.resource;
    if (!resource) return null;
    const href = linkFor(resource.kind, row.id);
    return h('li', { class: 'dash-item' }, h('span', { class: 'dash-item-icon' }, icon(RESOURCE_ICONS[resource.kind] ?? 'doc', { size: 16 })),
      h('div', {}, href ? h('a', { href, text: resource.name || row.id, onclick: () => panel.close() })
        : h('strong', { text: resource.name || row.id }),
      h('small', { text: RESOURCE_LABELS[resource.kind] ?? 'Resource' })),
      href ? icon('chevronRight', { size: 16 }) : null);
  }

  function open(current, key) {
    drawer = current;
    trigger = key;
    paintDrawer();
    panel.showModal();
  }

  function openItems(card, bucket, title, key) {
    const current = { type: 'items', card, bucket, title, site, scope: card.scope === 'organisationWide' ? 'Organisation-wide' : selectedSite(),
      items: [], next: undefined, error: '', busy: false };
    open(current, key);
    void loadItems(current);
  }

  async function loadItems(current, cursor) {
    if (current.busy) return;
    current.busy = true;
    current.error = '';
    paintDrawer();
    try {
      const result = await client.dashboardItems(current.card.id, { bucket: current.bucket.id, siteId: current.site, cursor });
      if (drawer !== current || !panel.open) return;
      current.items = cursor ? [...current.items, ...result.items] : result.items;
      current.next = result.nextCursor;
    } catch (error) {
      if (drawer !== current || !panel.open) return;
      current.error = errorText(error, error.status === 404 ? 'This list is no longer available in your current scope.'
        : error.status === 400 && cursor ? 'This page has expired. Reload the list to continue.' : 'The list could not be loaded.');
      current.retry = error.status === 400 ? undefined : cursor;
    } finally {
      current.busy = false;
      if (drawer === current && panel.open) paintDrawer();
    }
  }

  function openManage() {
    const current = { type: 'manage', title: 'Manage view', version: view?.version, layout: view ? layoutOf(view) : null, error: viewError };
    open(current, 'manage');
    if (!current.layout) void reloadManage(current);
  }

  async function reloadManage(current) {
    await updateManage(current, () => client.dashboardView(), 'reload');
  }

  async function updateManage(current, write, mode) {
    if (current.saving) return;
    current.saving = true;
    current.error = '';
    current.conflict = false;
    paintDrawer();
    try {
      const next = await write();
      if (drawer !== current || !panel.open) return;
      viewRequest += 1;
      gettingView = false;
      view = next;
      viewError = '';
      render();
      current.layout = layoutOf(next);
      current.version = next.version;
      if (mode !== 'reload') {
        panel.close();
        notify(mode === 'reset' ? 'Dashboard layout reset.' : 'Dashboard layout saved.');
      }
    } catch (error) {
      if (drawer !== current || !panel.open) return;
      current.conflict = error.status === 409 || error.status === 422;
      current.error = errorText(error, error.status === 409 ? 'Your view changed in another session. Reload the saved view to continue.'
        : error.status === 422 ? 'Your eligible cards changed. Reload the saved view to continue.'
          : mode === 'reload' ? 'Your saved view could not be loaded.' : 'Your changes could not be saved.');
    } finally {
      current.saving = false;
      if (drawer === current && panel.open) paintDrawer();
    }
  }

  function paintDrawer() {
    const current = drawer;
    if (!current) return;
    const focus = panel.contains(document.activeElement) && document.activeElement.dataset.focus;
    const scroll = panel.querySelector('.dash-drawer-body')?.scrollTop ?? 0;
    panel.replaceChildren(
      h('header', { class: 'dash-drawer-head' },
        h('div', {},
          h('h2', { id: 'dash-drawer-title', text: current.title }),
          current.scope ? h('small', { text: `${CARDS[current.card.id].title} · ${current.scope}` }) : null),
        focusButton('Close', { icon: 'close', disabled: current.saving, onclick: () => panel.close() }, 'close')),
      ...(current.type === 'manage' ? manageBody(current) : [itemsBody(current)]));
    panel.querySelector('.dash-drawer-body').scrollTop = scroll;
    restoreFocus(panel, focus);
  }

  function itemsBody(current) {
    return h('div', { class: 'dash-drawer-body', 'aria-busy': String(current.busy) },
      current.items.length ? h('ul', { class: 'dash-items' }, current.items.map(renderItem)) : null,
      current.busy ? h('p', { role: 'status', class: 'dash-notice' }, 'Loading items…') : null,
      current.error ? h('p', { role: 'alert', class: 'dash-notice' }, current.error) : null,
      !current.items.length && !current.busy && !current.error ? message('check', 'No items in this list') : null,
      current.error ? focusButton('Reload list', { onclick: () => loadItems(current, current.retry) }, 'load')
        : current.next ? focusButton('Load more', { disabled: current.busy, onclick: () => loadItems(current, current.next) }, 'load') : null);
  }

  function manageBody(current) {
    const { layout } = current;
    const set = (next, key) => {
      current.layout = next;
      paintDrawer();
      restoreFocus(panel, key);
    };
    return [
      h('div', { class: 'dash-drawer-body', 'aria-busy': String(Boolean(current.saving)) },
        current.error ? h('div', { class: 'dash-notice', role: 'alert' },
          h('span', { text: current.error }),
          !layout || current.conflict ? btn('Reload saved view', { disabled: current.saving, onclick: () => reloadManage(current) }) : null) : null,
        !layout && !current.error ? h('p', { role: 'status' }, 'Loading your view…') : null,
        layout ? h('fieldset', { class: 'dash-layout-picker', disabled: current.saving },
          h('legend', {}, 'Layout'),
          [1, 2].map((count) => h('label', { class: 'dash-layout-option' },
            h('input', { type: 'radio', name: 'dash-columns', value: count, checked: layout.columns === count,
              'data-focus': `layout-${count}`, onchange: () => set(changeDashboardColumns(current.layout, count)) }),
            h('span', { text: count === 1 ? 'One column' : 'Two columns' }),
            h('span', { class: 'dash-layout-diagram', 'data-columns': count, 'aria-hidden': 'true' },
              Array.from({ length: count * 2 }, () => h('i')))))) : null,
        layout ? Array.from({ length: layout.columns }, (_, i) => placementColumn(current, i + 1, set)) : null),
      h('footer', { class: 'dash-drawer-foot' },
        btn('Reset to default', { disabled: !layout || current.saving || current.conflict,
          onclick: () => updateManage(current, () => client.resetDashboardView(current.version), 'reset') }),
        h('span', { class: 'dash-spacer' }),
        btn('Cancel', { disabled: current.saving, onclick: () => panel.close() }),
        btn('Save view', { kind: 'primary', disabled: !layout || current.saving || current.conflict,
          onclick: () => updateManage(current, () => client.saveDashboardView(current.version, current.layout), 'save') })),
    ];
  }

  function placementColumn(current, column, set) {
    const { layout } = current;
    const inColumn = layout.cards.filter((card) => card.column === column && Object.hasOwn(CARDS, card.cardId));
    const move = (id, here, before, key) => set({ ...current.layout, cards: moveDashboardCard(current.layout.cards, id, here, before) }, key);
    const drop = (event, before) => {
      if (!dragged || current.saving) return;
      event.preventDefault();
      event.stopPropagation();
      move(dragged, column, before, `visible-${dragged}`);
      dragged = null;
    };
    return h('section', { class: 'dash-placement', ondragover: (event) => { if (dragged && !current.saving) event.preventDefault(); },
      ondrop: (event) => drop(event) },
      h('h3', { text: `Column ${column}` }),
      inColumn.length ? h('ul', {}, inColumn.map(({ cardId, visible }, i) => {
        const title = CARDS[cardId].title;
        const key = `visible-${cardId}`;
        const control = (label, name, run, disabled) => h('button', { type: 'button', class: 'dash-order',
          title: label, 'aria-label': `${label} · ${title}`, disabled: current.saving || disabled, onclick: run }, icon(name, { size: 15 }));
        return h('li', { class: 'dash-placement-row', ondrop: (event) => drop(event, cardId) },
          h('span', { class: 'dash-grip', 'aria-hidden': 'true', draggable: String(!current.saving),
            ondragstart: (event) => { dragged = cardId; event.dataTransfer.setData('text/plain', cardId); },
            ondragend: () => { dragged = null; } }, '⠿'),
          h('label', {}, h('strong', { text: title }),
            h('input', { type: 'checkbox', checked: visible, disabled: current.saving, 'data-focus': key,
              'aria-label': `Show ${title}`, onchange: (event) => {
                current.layout = { ...current.layout, cards: current.layout.cards.map((card) => card.cardId === cardId ? { ...card, visible: event.target.checked } : card) };
              } })),
          h('div', { class: 'dash-placement-actions' },
            control('Move up', 'chevronDown', () => move(cardId, column, inColumn[i - 1]?.cardId, key), i === 0),
            control('Move down', 'chevronDown', () => move(cardId, column, inColumn[i + 2]?.cardId, key), i === inColumn.length - 1),
            layout.columns === 2 ? control(`Move to column ${3 - column}`, 'chevronRight', () => move(cardId, 3 - column, undefined, key)) : null));
      })) : h('p', { text: 'No cards in this column.' }));
  }

  return { element: root, activate, leave: () => { if (panel.open) panel.close(); } };
}
