// The floor plans page's person menu, and what it hides from someone who
// can't use it. The server refuses those requests anyway; hiding the
// controls only spares a person buttons that would fail.
//
// <html data-cannot> lists the capabilities the person lacks, and
// styles.css hides each [data-needs] control whose capability is listed.
// On a static preview there is no /api/v1/me and nothing is hidden.
//
// A role can be held at a site, building or floor rather than everywhere,
// so what is hidden depends on the plan open: main.js calls showFor
// whenever it opens one.
import { createApi } from './api.js';
import { initials, can } from './admin/model.js';

export const EDITING = ['plans.edit', 'plans.review'];

/** The capabilities of EDITING that me lacks; anonymous viewers lack them all. */
export const lacking = (me) => EDITING.filter((c) => !can(me, c));

let planApi = null;
let fallback = [];
let openPlan = '';
let asked = 0;

/**
 * showFor hides the controls the person can't use on the plan now open,
 * asking the server what they may do with it: a role can be held at one
 * floor and not the next. Until it answers, and for a plan it doesn't
 * know (the built-in examples), what they hold anywhere decides.
 */
export async function showFor(planId, doc = document) {
  openPlan = planId;
  const ticket = ++asked;
  doc.documentElement.dataset.cannot = fallback.join(' ');
  if (!planApi || !planId) return;
  try {
    const { capabilities } = await planApi.permissions(planId);
    if (ticket === asked) doc.documentElement.dataset.cannot = EDITING.filter((c) => !capabilities.includes(c)).join(' ');
  } catch {
    // Not a server plan, or the server is older: keep the fallback.
  }
}

export async function startAccount(doc = document, api = createApi()) {
  const $ = (sel) => doc.querySelector(sel);
  let me;
  try {
    me = await api.me();
  } catch (err) {
    if (err.status === 401) {
      // Viewing anonymously, which an administrator allowed.
      doc.documentElement.dataset.cannot = EDITING.join(' ');
      $('#account').hidden = false;
      $('#account-sign-in').hidden = false;
      $('#account-sign-in').href = `/login.html?next=${encodeURIComponent(location.pathname + location.search)}`;
    }
    return null;
  }
  fallback = lacking(me);
  planApi = api;
  // A plan may have opened while me was on its way.
  await showFor(openPlan, doc);
  $('#account').hidden = false;
  const open = $('#account-open');
  open.hidden = false;
  $('#account-avatar').textContent = initials(me.name || me.email || '');
  $('#account-label').textContent = `Account: ${me.name}`;
  open.title = me.name;
  $('#account-name').textContent = me.name;
  $('#account-email').textContent = me.email ?? '';
  $('#account-admin').hidden = !(can(me, 'places.manage') || can(me, 'identity.manage'));
  $('#account-tokens').hidden = !can(me, 'tokens.own');
  const menu = $('#account-menu');
  const close = () => { menu.hidden = true; open.setAttribute('aria-expanded', 'false'); };
  open.addEventListener('click', (e) => {
    e.stopPropagation();
    menu.hidden = !menu.hidden;
    open.setAttribute('aria-expanded', String(!menu.hidden));
  });
  doc.addEventListener('click', (e) => { if (!menu.contains(e.target)) close(); });
  doc.addEventListener('keydown', (e) => { if (e.key === 'Escape') close(); });
  $('#account-sign-out').addEventListener('click', async () => {
    await api.signOut().catch(() => {});
    location.assign('/login.html');
  });
  return me;
}
