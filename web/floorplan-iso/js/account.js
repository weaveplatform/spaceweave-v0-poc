// The floor plans page's person menu, and what it hides from someone who
// can't use it. The server refuses those requests anyway; hiding the
// controls only spares a person buttons that would fail.
//
// <html data-cannot> lists the capabilities the person lacks, and
// styles.css hides each [data-needs] control whose capability is listed.
// On a static preview there is no /api/v1/me and nothing is hidden.
import { createApi } from './api.js';
import { initials, can } from './admin/model.js';

export const EDITING = ['plans.edit', 'plans.review'];

/** The capabilities of EDITING that me lacks; anonymous viewers lack them all. */
export const lacking = (me) => EDITING.filter((c) => !can(me, c));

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
  doc.documentElement.dataset.cannot = lacking(me).join(' ');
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
