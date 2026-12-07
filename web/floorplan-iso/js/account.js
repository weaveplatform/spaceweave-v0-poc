// The floor plans page's person menu, and what it hides from someone who
// can't use it. The server refuses those requests anyway; hiding the
// controls only spares a person buttons that would fail.
//
// <html data-cannot> lists the capabilities the person lacks, and
// styles.css hides each [data-needs] control whose capability is listed.
// On a static preview there is no /api/v1/me and nothing is hidden.
//
// Access is decided per place and plan, so what is hidden changes with the
// floor shown: showPlanAccess narrows data-cannot to what the person may do
// to that plan, read from /api/v1/me/access.
import { createApi } from './api.js';
import { initials, can } from './admin/model.js';

export const EDITING = ['plans.edit', 'plans.review'];

/** The capabilities of EDITING that me lacks; anonymous viewers lack them all. */
export const lacking = (me) => EDITING.filter((c) => !can(me, c));

/** What may be done to plan id: its own entry in access, or, for a plan the
 * server didn't list (an example plan), what me holds everywhere. */
export function planCapabilities(access, me, id) {
  const own = access?.objects?.[`plan:${id}`];
  if (own) return own;
  return me?.capabilities ?? [];
}

/** The capabilities of EDITING held on at least one plan: the import button
 * shows for someone who may edit anywhere, and the plan they import is
 * theirs. */
export const lackingEverywhere = (me) => EDITING.filter((c) => !(me?.somewhere ?? me?.capabilities ?? []).includes(c));

let account = { me: null, access: null, doc: null };

/** showPlanAccess hides the controls plan id would refuse, and says whose
 * it is. */
export function showPlanAccess(id, doc = account.doc ?? document) {
  const { me, access } = account;
  if (!me) return;
  const caps = planCapabilities(access, me, id);
  doc.documentElement.dataset.cannot = EDITING.filter((c) => !caps.includes(c)).join(' ');
  const owner = doc.querySelector('#plan-owner');
  if (!owner) return;
  const name = access?.owners?.[`plan:${id}`];
  owner.hidden = !name;
  owner.textContent = name ? `Uploaded by ${name === me.name ? 'you' : name}${caps.includes('plans.edit') && !(me.capabilities ?? []).includes('plans.edit') ? '; you may edit it' : ''}` : '';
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
  doc.documentElement.dataset.cannot = lackingEverywhere(me).join(' ');
  account = { me, access: await api.myAccess().catch(() => null), doc };
  $('#account').hidden = false;
  const open = $('#account-open');
  open.hidden = false;
  $('#account-avatar').textContent = initials(me.name || me.email || '');
  $('#account-label').textContent = `Account: ${me.name}`;
  open.title = me.name;
  $('#account-name').textContent = me.name;
  $('#account-email').textContent = me.email ?? '';
  // Someone who manages one site still has an admin page: their site.
  const somewhere = me.somewhere ?? me.capabilities ?? [];
  $('#account-admin').hidden = !(somewhere.includes('places.manage') || can(me, 'identity.manage'));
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
