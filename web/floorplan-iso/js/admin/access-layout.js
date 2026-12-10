import { accessGroups, accessSection, isAccessSection } from './navigation.js';
import { icon } from './icons.js';

// Each result view uses the same toolbar and states. Data and actions remain
// with the page that owns that workflow.
export function createAccessLayout({ h, btn, empty }) {
  const search = (label, value, change, placeholder = label) => h('form', {
    class: 'access-search-form', role: 'search', 'aria-label': label,
    onsubmit: (event) => {
      event.preventDefault();
      change(new FormData(event.currentTarget).get('query').trim());
    },
  }, h('label', { class: 'adm-search-box access-search' }, icon('search', { size: 16 }),
    h('input', { type: 'search', name: 'query', placeholder, value, 'aria-label': label,
      'data-access-focus': label, oninput: (event) => { if (!event.target.value && value) change(''); } })),
  btn('Search', { type: 'submit' }));

  const select = (label, value, options, change) => h('select', {
    class: 'adm-select', 'aria-label': label, 'data-access-focus': label,
    onchange: (event) => change(event.target.value),
  }, options.map(([id, title]) => h('option', { value: id, selected: id === value, text: title })));

  function results({ label, filters = [], count, pager, body }) {
    return h('section', { class: 'access-results', 'aria-label': label },
      filters.length || count ? h('div', { class: 'access-toolbar' },
        filters, count ? h('span', { class: 'access-result-count', role: 'status', text: count }) : null) : null,
      h('div', { class: 'access-result-body' }, body),
      pager ? h('footer', { class: 'access-page-controls' }, pager) : null);
  }

  function status({ heading, text, retry, loading }) {
    return h('section', { class: 'access-results access-status', role: loading ? 'status' : 'alert', 'aria-busy': loading ? 'true' : null },
      empty({ icon: loading ? 'refresh' : 'info', title: heading, text, actions: retry ? [btn('Try again', { onclick: retry, icon: 'refresh' })] : [], bare: true }));
  }

  function nav(me, id, go) {
    const active = accessSection(id);
    if (!isAccessSection(id)) return [];
    const groups = accessGroups(me);
    return [
      h('div', { class: 'access-rail' },
        h('h2', { text: 'Access management' }),
        groups.map(([label, pages]) => h('section', {},
          h('h3', { text: label }),
          pages.map(([id, name, symbol]) => h('a', {
            class: 'access-nav-link', href: `#${id}`, 'aria-current': active === id ? 'page' : null,
          }, icon(symbol, { size: 16 }), name))))),
      h('label', { class: 'access-compact-nav' }, h('span', { text: 'Access management' }),
        h('select', { class: 'adm-select', onchange: (event) => go(event.target.value) },
          groups.map(([label, pages]) => h('optgroup', { label },
            pages.map(([id, name]) => h('option', { value: id, text: name, selected: active === id })))))),
    ];
  }

  return { search, select, results, status, nav };
}
