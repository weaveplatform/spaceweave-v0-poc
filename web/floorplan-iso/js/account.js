// The floor plans page's person menu, and what it hides from someone who
// can't use it. The server refuses those requests anyway; hiding the
// controls only spares a person buttons that would fail.
//
// <html data-cannot> lists the actions the person may not take, and
// styles.css hides each [data-needs] control whose action is listed. The
// plan actions are decided on the open plan's SRN (GET
// /floorplans/{id}/permissions), as the requests themselves will be: a
// policy may allow editing one floor and not the next. On a static preview
// there is no /api/v1/me and nothing is hidden.
import { createApi } from './api.js';
import { initials, may, sectionsFor } from './admin/model.js';

/** The actions a plan's controls need, decided on that plan. */
export const PLAN_ACTIONS = [
  'floorplans:UpdateFloorPlan', 'floorplans:RetraceFloorPlan', 'floorplans:ApproveFloorPlan',
  'floorplans:RejectFloorPlan', 'floorplans:DeleteFloorPlan',
];
/** Every action a control on the page needs; the rules in styles.css name each. */
export const EDITING = ['floorplans:UploadFloorPlan', ...PLAN_ACTIONS];

/**
 * The actions of EDITING that me may not take: the plan's from onPlan (what
 * the permissions route allowed on it) when given, the rest from what me's
 * policies allow somewhere. Anonymous viewers may take none.
 */
export function lacking(me, onPlan) {
  const held = new Set(me?.actions ?? []);
  return EDITING.filter((a) => !(onPlan && PLAN_ACTIONS.includes(a) ? onPlan.includes(a) : held.has(a)));
}

let who = null;
let shown = 0;

/**
 * planOpened decides the open plan's controls on its SRN and shows the
 * SRN. A plan the server doesn't hold (a built-in example) keeps the
 * person-wide answer.
 */
export async function planOpened(id, doc = document, api = createApi()) {
  const ticket = ++shown;
  const srn = doc.querySelector('#plan-srn');
  if (!who) return;
  let allowed = null;
  try {
    allowed = await api.permissions(id);
  } catch { /* not a stored plan, or gone: person-wide */ }
  if (ticket !== shown) return; // a later plan won
  doc.documentElement.dataset.cannot = lacking(who, allowed?.actions).join(' ');
  if (srn) {
    srn.hidden = !allowed?.srn;
    srn.replaceChildren(...(allowed?.srn ? ['SRN ', Object.assign(doc.createElement('code'), { textContent: allowed.srn })] : []));
  }
  return allowed?.actions ?? who.actions;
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
  who = me;
  doc.documentElement.dataset.cannot = lacking(me).join(' ');
  $('#account').hidden = false;
  const open = $('#account-open');
  open.hidden = false;
  $('#account-avatar').textContent = initials(me.name || me.email || '');
  $('#account-label').textContent = `Account: ${me.name}`;
  open.title = me.name;
  $('#account-name').textContent = me.name;
  $('#account-email').textContent = me.email ?? '';
  // The dashboard can explain an empty scope to a signed-in person. Keep
  // the viewer's admin entry tied to an actual administrative section.
  $('#account-admin').hidden = !sectionsFor(me).some((section) => !['overview', 'actions', 'tokens'].includes(section));
  $('#account-tokens').hidden = !may(me, 'identity:ListPersonalTokens');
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
