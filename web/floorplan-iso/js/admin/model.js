// The admin page's state, kept free of the DOM so it can be tested in Node:
// the places tree, what is selected, which plans are where, and the checks
// a form makes before it sends anything. The limits must match
// internal/workplace/core.

export const MAX_NAME = 80;
export const MAX_ADDRESS = 200;
export const MIN_ORDINAL = -20;
export const MAX_ORDINAL = 200;
const REGION = /^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$/;

/** Indexes a places tree (GET /operator/v1/places) by id. */
export function indexPlaces(places) {
  const byId = new Map();
  const org = places.organisation;
  byId.set(org.id, { kind: 'organisation', record: org, parent: null, children: (places.sites ?? []).map((s) => s.id) });
  for (const site of places.sites ?? []) {
    const buildings = site.buildings ?? [];
    byId.set(site.id, { kind: 'site', record: site, parent: org.id, children: buildings.map((b) => b.id) });
    for (const b of buildings) {
      const floors = b.floors ?? [];
      byId.set(b.id, { kind: 'building', record: b, parent: site.id, children: floors.map((f) => f.id) });
      for (const f of floors) byId.set(f.id, { kind: 'floor', record: f, parent: b.id, children: [] });
    }
  }
  return byId;
}

/** The path from the organisation down to id, for the breadcrumb. */
export function trail(index, id) {
  const out = [];
  for (let node = index.get(id); node; node = index.get(node.parent)) out.unshift(node);
  return out;
}

/** The plan ids on any floor, mapped to their floor. */
export function floorsOfPlans(index) {
  const out = new Map();
  for (const node of index.values()) {
    if (node.kind !== 'floor') continue;
    for (const ref of node.record.plans) out.set(ref.id, node.record);
  }
  return out;
}

/** Catalogue plans on no floor, newest first: left-over imports. */
export function unassigned(plans, index) {
  const placed = floorsOfPlans(index);
  return plans.filter((p) => !placed.has(p.id))
    .sort((a, b) => String(b.createdAt ?? '').localeCompare(String(a.createdAt ?? '')));
}

/**
 * A floor's plans joined to the catalogue: each revision with its entry
 * (null when the plan has been deleted since) and whether it may become
 * current (only an approved plan may).
 */
export function revisions(floor, plans) {
  const byId = new Map(plans.map((p) => [p.id, p]));
  return floor.plans.map((ref) => {
    const entry = byId.get(ref.id) ?? null;
    return {
      id: ref.id,
      assignedAt: ref.assignedAt,
      entry,
      current: floor.current === ref.id,
      canBeCurrent: entry?.status === 'approved' && floor.current !== ref.id,
    };
  });
}

/** The ordinal a new floor in building should get: one above the top floor. */
export function nextOrdinal(building) {
  const floors = building.floors ?? [];
  if (floors.length === 0) return 0;
  return Math.min(MAX_ORDINAL, Math.max(...floors.map((f) => f.ordinal)) + 1);
}

function text(field, value, limit, required) {
  if (value === '' || value == null) return required ? [`${field} is required`] : [];
  if ([...value].length > limit) return [`${field} must be at most ${limit} characters`];
  if (value.trim() !== value) return [`${field} must not start or end with spaces`];
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f-\u009f]/.test(value)) return [`${field} must be one line of text`];
  return [];
}

/** Problems with an organisation form, in the server's words. */
export function checkOrganisation({ name, region }) {
  const p = text('name', name, MAX_NAME, true);
  if (region && !REGION.test(region)) p.push('region must be lowercase letters, digits and hyphens, at most 40');
  return p;
}

/**
 * Problems with a site form. Whether the timezone is a real one is the
 * server's to say: browsers' lists of IANA names leave out aliases it knows.
 */
export function checkSite({ name, address, timezone, latitude, longitude }) {
  const p = [...text('name', name, MAX_NAME, true), ...text('address', address, MAX_ADDRESS, false)];
  if (!timezone) p.push('timezone is required (an IANA name such as Europe/London)');
  if ((latitude == null) !== (longitude == null)) p.push('latitude and longitude are set together or not at all');
  if (latitude != null && !(latitude >= -90 && latitude <= 90)) p.push('latitude must be between -90 and 90');
  if (longitude != null && !(longitude >= -180 && longitude <= 180)) p.push('longitude must be between -180 and 180');
  return p;
}

/** Problems with a building form. */
export const checkBuilding = ({ name }) => text('name', name, MAX_NAME, true);

/** Problems with a floor form. */
export function checkFloor({ name, ordinal }) {
  const p = text('name', name, MAX_NAME, true);
  if (!Number.isInteger(ordinal) || ordinal < MIN_ORDINAL || ordinal > MAX_ORDINAL) {
    p.push(`ordinal must be a whole number between ${MIN_ORDINAL} and ${MAX_ORDINAL}`);
  }
  return p;
}

/**
 * A site form's values as the API takes them: blanks dropped, coordinates
 * as numbers.
 */
export function siteInput(form) {
  const num = (v) => (v === '' || v == null ? null : Number(v));
  const out = { name: form.name.trim(), timezone: form.timezone.trim() };
  if (form.address?.trim()) out.address = form.address.trim();
  const latitude = num(form.latitude);
  const longitude = num(form.longitude);
  if (latitude != null) out.latitude = latitude;
  if (longitude != null) out.longitude = longitude;
  return out;
}

/** What to tell an admin about a failed request, and whether to reload. */
export function explain(err) {
  if (err?.status === 401) return { message: 'Your session has ended. Sign in again.', signedOut: true };
  if (err?.status === 403) return { message: "You don't have permission to do that. An administrator can give you a role that does." };
  if (err?.status === 409 && /changed since/.test(err.message)) {
    return { message: 'Someone else changed this while you were editing. It has been reloaded; make your change again.', reload: true };
  }
  return { message: err?.message || 'Something went wrong.', reload: true };
}

// ---- what the overview, the search and the plan filters show

/** Plan statuses grouped as an admin thinks of them, each with a tone. */
export const STATUS_GROUPS = [
  { id: 'approved', label: 'Approved', statuses: ['approved'], tone: 'ok' },
  { id: 'review', label: 'Ready for review', statuses: ['draft'], tone: 'warn' },
  { id: 'working', label: 'In progress', statuses: ['queued', 'converting', 'tracing'], tone: 'info' },
  { id: 'failed', label: 'Failed', statuses: ['failed'], tone: 'bad' },
];

/** The STATUS_GROUPS id a plan status falls in, or 'other'. */
export function statusGroup(status) {
  return STATUS_GROUPS.find((g) => g.statuses.includes(status))?.id ?? 'other';
}

/** Where a place is, below the organisation: "HQ › Tower A". */
export function placePath(index, id) {
  return trail(index, id).slice(1).map((n) => n.record.name).join(' › ');
}

/**
 * The overview's numbers: how many of each place and plan, and what needs an
 * admin: floors no one can see a plan on, and plans on no floor.
 */
export function summarise(index, plans) {
  const count = { site: 0, building: 0, floor: 0 };
  const bare = [];
  for (const node of index.values()) {
    if (node.kind in count) count[node.kind] += 1;
    if (node.kind === 'floor' && !node.record.current) bare.push({ id: node.record.id, name: node.record.name, path: placePath(index, node.parent) });
  }
  const byGroup = Object.fromEntries(STATUS_GROUPS.map((g) => [g.id, 0]));
  for (const p of plans) {
    const g = statusGroup(p.status);
    if (g in byGroup) byGroup[g] += 1;
  }
  return {
    sites: count.site, buildings: count.building, floors: count.floor, plans: plans.length,
    byGroup, floorsWithoutCurrent: bare, unassigned: unassigned(plans, index),
  };
}

/** Places whose name contains query (ignoring case), at most limit. */
export function searchPlaces(index, query, limit = 12) {
  const q = query.trim().toLowerCase();
  if (!q) return [];
  const out = [];
  for (const node of index.values()) {
    if (node.kind === 'organisation' || !node.record.name.toLowerCase().includes(q)) continue;
    out.push({ id: node.record.id, kind: node.kind, name: node.record.name, path: placePath(index, node.parent) });
    if (out.length === limit) break;
  }
  return out;
}

/** How many plans fall under each filter, for the filter panel's counts. */
export function planFacets(plans, index) {
  const placed = floorsOfPlans(index);
  const groups = Object.fromEntries(STATUS_GROUPS.map((g) => [g.id, 0]));
  const placement = { assigned: 0, unassigned: 0 };
  for (const p of plans) {
    const g = statusGroup(p.status);
    if (g in groups) groups[g] += 1;
    placement[placed.has(p.id) ? 'assigned' : 'unassigned'] += 1;
  }
  return { groups, placement };
}

/**
 * The plans a filter keeps, newest first: the query matches the title or id;
 * an empty set of groups or placements keeps them all.
 */
export function filterPlans(plans, index, { query = '', groups = new Set(), placement = new Set(), site = '' } = {}) {
  const placed = floorsOfPlans(index);
  const q = query.trim().toLowerCase();
  return plans
    .filter((p) => {
      const floor = placed.get(p.id);
      const ancestors = floor && (site || q) ? trail(index, floor.id).slice(1) : [];
      return (!site || ancestors.some((node) => node.kind === 'site' && node.record.id === site))
        && (!q || [p.title, p.id, ...ancestors.map((node) => node.record.name)].filter(Boolean).join(' ').toLowerCase().includes(q));
    })
    .filter((p) => groups.size === 0 || groups.has(statusGroup(p.status)))
    .filter((p) => placement.size === 0 || placement.has(placed.has(p.id) ? 'assigned' : 'unassigned'))
    .sort((a, b) => String(b.createdAt ?? '').localeCompare(String(a.createdAt ?? '')));
}

/** Problems with the new buildings a site wizard will add. */
export function checkBuildingNames(names) {
  const p = [];
  const seen = new Set();
  for (const name of names) {
    for (const problem of checkBuilding({ name })) p.push(`building ${problem}`);
    const key = name.toLowerCase();
    if (name && seen.has(key)) p.push(`there are two buildings called ${name}`);
    seen.add(key);
  }
  return p;
}

/** The site wizard's steps; each checks only its own fields. */
export const SITE_STEPS = [
  { id: 'details', label: 'Site details' },
  { id: 'location', label: 'Location (optional)' },
  { id: 'buildings', label: 'Buildings (optional)' },
  { id: 'summary', label: 'Summary' },
];

/** Problems with one step of the site wizard, given everything entered so far. */
export function checkSiteStep(step, draft) {
  const s = siteInput(draft);
  const all = checkSite({ ...s, address: s.address ?? '', latitude: s.latitude ?? null, longitude: s.longitude ?? null });
  const location = (p) => /^(address|latitude|longitude)/.test(p);
  switch (step) {
    case 'details': return all.filter((p) => !location(p));
    case 'location': return all.filter(location);
    case 'buildings': return checkBuildingNames(draft.buildings ?? []);
    default: return [...all, ...checkBuildingNames(draft.buildings ?? [])];
  }
}

// ---- access: people, roles, tokens and sign-in settings. The limits must
// match internal/identity/core.

export const MAX_EMAIL = 254;
export const MAX_ROLE_NAME = 60;
export const MAX_DESCRIPTION = 200;
export const MAX_TOKEN_NAME = 80;
export const MAX_TOKEN_DAYS = 366;
export const MIN_IDLE_MINUTES = 5;
export const MAX_SESSION_HOURS = 90 * 24;
const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

/** Whether the signed-in person (GET /api/v1/me) holds a capability. */
export const can = (me, capability) => Boolean(me?.capabilities?.includes(capability));

/** Up to two letters for an avatar: the initials of a name, or of an email. */
export function initials(name = '') {
  const words = name.replace(/@.*/, '').split(/[\s._-]+/).filter(Boolean);
  if (words.length === 0) return '?';
  const letters = words.length === 1 ? words[0].slice(0, 2) : words[0][0] + words[words.length - 1][0];
  return letters.toUpperCase();
}

/** may says whether some policy of me's allows action somewhere. */
export const may = (me, action) => Boolean(me?.actions?.includes(action));

/**
 * SECTIONS are the admin page's sections and the action each needs, in the
 * order the sidebar lists them. Holding the action somewhere is enough to
 * open a section: what it lists is filtered by the server on each record's
 * SRN, as IAM's console lists only what the caller may see.
 */
export const SECTIONS = [
  ['overview', null], ['places', 'places:ListSites'], ['plans', 'places:ListSites'],
  ['organisation', 'places:UpdateOrganisation'],
  ['users', 'identity:ListUsers'], ['groups', 'identity:ListGroups'], ['api-tokens', 'identity:ListApplicationTokens'],
  ['policies', 'identity:ListPolicies'], ['guardrails', 'identity:ListGuardrails'],
  ['simulator', 'identity:SimulatePrincipalPolicy'],
  ['sso', 'identity:ListIdentityProviders'], ['sign-in', 'identity:GetAccessSettings'], ['audit', 'events:ListEvents'],
  ['webhooks', 'events:ListSubscriptions'],
  ['tokens', 'identity:ListPersonalTokens'], ['actions', null],
];

/** The dashboard opens for a signed-in person and applies scope on the server. */
export function sectionsFor(me) {
  if (!me) return [];
  return SECTIONS.filter(([id, action]) => action === null || may(me, action) || (id === 'plans' && may(me, 'floorplans:ListFloorPlans'))).map(([id]) => id);
}

/** Where a person lands: the first section they may open that does something. */
export const homeFor = (me) => sectionsFor(me).find((s) => !['places', 'actions'].includes(s)) ?? 'none';

// ---- policies, as IAM has them

/** The kinds of detail page, by the prefix of their address, and the section each belongs to. */
export const DETAIL_PAGES = { user: 'users', group: 'groups', token: 'api-tokens', policy: 'policies', webhook: 'webhooks' };

/** detailOf reads "group/editor" as { kind: 'group', id: 'editor' }; null for a section. */
export function detailOf(route) {
  const [kind, id] = (route ?? '').split('/');
  return DETAIL_PAGES[kind] && id ? { kind, id } : null;
}

/** detailHref is a detail page's address, optionally on a tab. */
export const detailHref = (kind, id, tab = '') => `#${kind}/${encodeURIComponent(id)}${tab ? `/${tab}` : ''}`;

/**
 * parseRoute splits an address after the # into the page and its tab:
 * "users/x" is the users section on tab x, "group/editor/members" the
 * editor group's page on its members tab.
 */
export function parseRoute(hash) {
  const parts = (hash ?? '').replace(/^#/, '').split('/').map((p) => { try { return decodeURIComponent(p); } catch { return p; } });
  if (DETAIL_PAGES[parts[0]] && parts[1]) return { id: `${parts[0]}/${parts[1]}`, tab: parts[2] ?? '' };
  return { id: parts[0] ?? '', tab: parts[1] ?? '' };
}

/** routeHash is the address for a page and tab, the inverse of parseRoute. */
export function routeHash(id, tab = '') {
  const d = detailOf(id);
  return d ? detailHref(d.kind, d.id, tab) : `#${id}${tab ? `/${tab}` : ''}`;
}

/**
 * candidates are the people who can be added to a group: active, not in
 * it already, and matching the search on name or email.
 */
export function candidates(users, members, query = '') {
  const inGroup = new Set(members.map((m) => m.id));
  const q = query.trim().toLowerCase();
  return users.filter((u) => u.status === 'active' && !inGroup.has(u.id)
    && (!q || u.name.toLowerCase().includes(q) || u.email.toLowerCase().includes(q)));
}

/** memberCountText is how many people a group has, in words. */
export const memberCountText = (n) => (n === 1 ? '1 member' : `${n ?? 0} members`);

/** activeMembers is how many of a group's members are active: the last active administrator can't be removed. */
export const activeMembers = (members) => members.filter((m) => m.status === 'active').length;

/**
 * advisorRows groups last-accessed records by service, newest first,
 * with every service an attached policy names but nobody has used.
 */
export function advisorRows(accessed, services = []) {
  const by = new Map(services.map((s) => [s, []]));
  for (const a of accessed) {
    if (!by.has(a.service)) by.set(a.service, []);
    by.get(a.service).push(a);
  }
  return [...by].map(([service, actions]) => ({
    service, actions, last: actions.reduce((m, a) => (!m || a.at > m ? a.at : m), null),
  })).sort((a, b) => (b.last ?? '').localeCompare(a.last ?? '') || a.service.localeCompare(b.service));
}

export const POLICY_VERSION = '2026-12-01';
export const MAX_POLICY_NAME = 128;
export const MAX_POLICY_DESCRIPTION = 1000;
export const MAX_POLICY_VERSIONS = 5;
const POLICY_NAME = /^[A-Za-z0-9+=,.@_-]{1,128}$/;

/** A new policy's starting document: an empty allow to fill in. */
export function policyStarter(kind = 'identity') {
  const statement = kind === 'guardrail'
    ? [{ Sid: 'AllowEverythingElse', Effect: 'Allow', Action: '*', Resource: '*' },
      { Sid: 'DenySomething', Effect: 'Deny', Action: ['floorplans:DeleteFloorPlan'], Resource: '*' }]
    : [{ Sid: 'Statement1', Effect: 'Allow', Action: ['floorplans:GetFloorPlan', 'floorplans:ListFloorPlans'], Resource: '*' }];
  return JSON.stringify({ Version: POLICY_VERSION, Statement: statement }, null, 2);
}

/** Problems with a policy's name, in the server's words. */
export function checkPolicyName(name) {
  const v = (name ?? '').trim();
  if (!v) return ['enter a name'];
  if (!POLICY_NAME.test(v)) return [`the name may have letters, digits and +=,.@_- only, up to ${MAX_POLICY_NAME}`];
  return [];
}

/**
 * jsonProblem is what's wrong with text as JSON, before the server's
 * fuller validation; '' when it parses.
 */
export function jsonProblem(text) {
  try {
    JSON.parse(text);
    return '';
  } catch (err) {
    return `the policy isn't valid JSON: ${err.message}`;
  }
}

/** Formats a stored document for the editor; text that isn't JSON stays as it is. */
export function prettyPolicy(text) {
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

export const FINDING_TONES = { ERROR: 'bad', SECURITY_WARNING: 'warn', SUGGESTION: '' };
export const FINDING_LABELS = { ERROR: 'Error', SECURITY_WARNING: 'Security warning', SUGGESTION: 'Suggestion' };
/** Whether findings stop a policy being saved: only errors do, as in Access Analyzer. */
export const blocking = (findings) => (findings ?? []).some((f) => f.severity === 'ERROR');

export const OUTCOMES = {
  allowed: { label: 'Allowed', tone: 'ok' },
  explicitDeny: { label: 'Denied explicitly', tone: 'bad' },
  implicitDeny: { label: 'Denied implicitly', tone: 'warn' },
};

/** reasonText says which statement decided: "DenyPlanDeletion v1 · OnlyAdministratorsDelete (guardrail)". */
export function reasonText(r) {
  const ceiling = r.ceiling ? ' (not allowed by it)' : '';
  const kind = r.kind && r.kind !== 'identity' ? ` (${r.kind})` : '';
  return `${r.policy}${r.version ? ` ${r.version}` : ''} · ${r.sid}${kind}${ceiling}`;
}

/** viaText says how a principal holds a policy. */
export function viaText(via, groupNames = new Map()) {
  if (!via || via === 'direct') return 'Directly';
  if (via === 'inline') return 'Inline';
  if (via === 'setting') return 'Sign-in setting';
  const [, id, inline] = via.split(':');
  const name = groupNames.get(id) ?? id;
  return inline ? `Group ${name} (inline)` : `Group ${name}`;
}

export const POLICY_TYPES = { 'spaceweave-managed': 'Spaceweave managed', 'customer-managed': 'Customer managed' };
export const POLICY_KINDS = { identity: 'Permissions policy', guardrail: 'Guardrail' };

/** filterPolicies narrows the list as IAM's console does: by type, kind and a name search. */
export function filterPolicies(policies, { type = '', kind = '', query = '' } = {}) {
  const q = query.trim().toLowerCase();
  return (policies ?? []).filter((p) => (!type || p.type === type) && (!kind || p.kind === kind)
    && (!q || p.name.toLowerCase().includes(q) || (p.description ?? '').toLowerCase().includes(q)));
}

/** filterActions narrows the catalogue by service, access level and a search of names and descriptions. */
export function filterActions(actions, { service = '', level = '', query = '' } = {}) {
  const q = query.trim().toLowerCase();
  return (actions ?? []).filter((a) => (!service || a.action.startsWith(`${service}:`)) && (!level || a.accessLevel === level)
    && (!q || a.action.toLowerCase().includes(q) || a.description.toLowerCase().includes(q)));
}

/** The services the catalogue names, in its order. */
export const servicesOf = (actions) => [...new Set((actions ?? []).map((a) => a.action.split(':')[0]))];

/** lines reads a textarea of one entry per line or comma. */
export const lines = (text) => (text ?? '').split(/[\n,]/).map((l) => l.trim()).filter(Boolean);

/** Problems with a simulation before it is sent. */
export function checkSimulation({ principal, actions }) {
  const p = [];
  if (!principal) p.push('choose who to simulate');
  if (!actions.length) p.push('enter at least one action, such as floorplans:GetFloorPlan or floorplans:*');
  return p;
}

/** The input the simulator sends, from the form. */
export function simulationInput({ principal, actions, resources, currentTime, authMethod }) {
  const [type, ...id] = principal.split(':');
  return {
    principal: { type, id: id.join(':') },
    actions: lines(actions),
    ...(lines(resources).length ? { resources: lines(resources) } : {}),
    ...(currentTime ? { currentTime: new Date(currentTime).toISOString() } : {}),
    ...(authMethod ? { authMethod } : {}),
  };
}

function checkText(label, value, most, { required = true } = {}) {
  const v = (value ?? '').trim();
  if (required && !v) return [`enter ${label}`];
  if ([...v].length > most) return [`${label} must be at most ${most} characters`];
  return [];
}

export function checkInvite({ name, email, roles }) {
  return [
    ...checkText('a name', name, MAX_NAME),
    ...(EMAIL.test((email ?? '').trim()) && email.trim().length <= MAX_EMAIL ? [] : ['enter an email address, such as alex@example.com']),
    ...(roles?.length ? [] : ['choose at least one role']),
  ];
}

export function checkRole({ name, description }, others = []) {
  const out = [...checkText('a name', name, MAX_ROLE_NAME), ...checkText('the description', description, MAX_DESCRIPTION, { required: false })];
  if (others.some((r) => r.name.trim().toLowerCase() === (name ?? '').trim().toLowerCase())) out.push('another group has that name');
  return out;
}

/** days is the form's text: blank for a token that never expires. */
export function checkToken({ name, days }) {
  const out = checkText('a name', name, MAX_TOKEN_NAME);
  if (days !== '' && days != null) {
    const n = Number(days);
    if (!Number.isInteger(n) || n < 1 || n > MAX_TOKEN_DAYS) out.push(`a token lasts from 1 to ${MAX_TOKEN_DAYS} days, or leave it blank for no end`);
  }
  return out;
}

/** A token form's values as the API's request. */
export function tokenInput({ name, days }) {
  return {
    name: name.trim(),
    ...(days !== '' && days != null ? { expiresInDays: Number(days) } : {}),
  };
}

export function checkSettings({ sessionIdleMinutes, sessionMaxHours }) {
  const idle = Number(sessionIdleMinutes);
  const most = Number(sessionMaxHours);
  const out = [];
  if (!Number.isInteger(most) || most < 1 || most > MAX_SESSION_HOURS) out.push(`a session lasts from 1 hour to ${MAX_SESSION_HOURS / 24} days in all`);
  if (!Number.isInteger(idle) || idle < MIN_IDLE_MINUTES) out.push(`an idle session lasts at least ${MIN_IDLE_MINUTES} minutes`);
  else if (Number.isInteger(most) && idle > most * 60) out.push('an idle session can\'t last longer than a session in all');
  return out;
}

/** Whether a token still works, for its badge: active, expired or never used. */
export function tokenState(token, now = Date.now()) {
  if (token.expiresAt && Date.parse(token.expiresAt) <= now) return { label: 'Expired', tone: 'bad' };
  return token.lastUsedAt ? { label: 'Active', tone: 'ok' } : { label: 'Not used yet', tone: 'hollow' };
}

export const USER_TONES = { active: 'ok', invited: 'warn', disabled: 'bad' };

/** The roles' names for a user's role ids, built-in first. */
export function roleNames(ids, roles) {
  const byId = new Map(roles.map((r) => [r.id, r]));
  return ids.map((id) => byId.get(id)?.name ?? id);
}

// ---- single sign-on providers. The limits match internal/identity/core.

export const MAX_PROVIDER_NAME = 60;
export const MAX_ISSUER = 300;
export const MAX_CLIENT_ID = 200;
export const MAX_CLIENT_SECRET = 1000;
export const MAX_GROUP = 200;
/** Where a provider sends people back; register it with the provider. */
export const CALLBACK_PATH = '/auth/oidc/callback';
export const ENTRA_ISSUER = 'https://login.microsoftonline.com/<tenant-id>/v2.0';
export const GOOGLE_ISSUER = 'https://accounts.google.com';
/** Matches MaxDirectoryKey in internal/identity/core. */
export const MAX_DIRECTORY_KEY = 10000;

/**
 * The identity providers the admin page sets up, in the order it offers
 * them. group is what a group is called in that provider's mapping rows.
 */
export const VENDORS = {
  entra: {
    label: 'Microsoft Entra ID', name: 'Microsoft', group: 'Group object ID',
    blurb: 'Work accounts in your Microsoft 365 tenant. Roles can follow security groups.',
  },
  google: {
    label: 'Google Workspace', name: 'Google', group: 'Group email, such as editors@example.com',
    blurb: 'Google Workspace or Cloud Identity accounts. Roles can follow Google groups.',
  },
  okta: {
    label: 'Okta', name: 'Okta', group: 'Group name',
    blurb: 'People in your Okta organisation. Roles can follow Okta groups.',
  },
  oidc: {
    label: 'Other OpenID Connect', name: '', group: 'Group',
    blurb: 'Any provider that speaks OpenID Connect, such as Auth0, Keycloak or Ping.',
  },
};

export const entraIssuer = (tenant) => `https://login.microsoftonline.com/${(tenant ?? '').trim()}/v2.0`;

/** The tenant in an Entra issuer URL, or "". */
export function entraTenant(issuer) {
  return /^https:\/\/login\.microsoftonline\.com\/([^/]+)\/v2\.0$/.exec(issuer ?? '')?.[1] ?? '';
}

/** An Okta issuer: the org's own server, or a custom authorization server. */
export function oktaIssuer(domain, server) {
  const host = (domain ?? '').trim().replace(/^https?:\/\//i, '').replace(/\/.*$/, '').toLowerCase();
  const id = (server ?? '').trim();
  return `https://${host}${id ? `/oauth2/${id}` : ''}`;
}

/** The Okta domain and authorization server in an issuer URL. */
export function oktaParts(issuer) {
  const m = /^https:\/\/([^/]+)(?:\/oauth2\/([^/]+))?$/.exec(issuer ?? '');
  return m ? { domain: m[1], server: m[2] ?? '' } : { domain: '', server: '' };
}

/** The issuer URL the provider form's values make. */
export function issuerOf(v) {
  switch (v.vendor) {
    case 'entra': return entraIssuer(v.tenant);
    case 'okta': return oktaIssuer(v.oktaDomain, v.oktaServer);
    case 'google': return GOOGLE_ISSUER;
    default: return (v.issuer ?? '').trim().replace(/\/$/, '');
  }
}

/**
 * The scopes a provider is asked for when the form names none. Okta's org
 * authorization server puts groups in the ID token only for the groups
 * scope; a custom one would refuse a scope it doesn't define, so it is
 * left to the server's default, openid profile email.
 */
export function vendorScopes(vendor, issuer) {
  return vendor === 'okta' && !oktaParts(issuer).server ? ['openid', 'profile', 'email', 'groups'] : [];
}

/** What is wrong with a Google service account key, or "". */
export function directoryKeyProblem(key) {
  if (key.length > MAX_DIRECTORY_KEY) return `the service account key must be at most ${MAX_DIRECTORY_KEY} characters`;
  try {
    const k = JSON.parse(key);
    if (k.type === 'service_account' && k.client_email && String(k.private_key ?? '').includes('PRIVATE KEY')) return '';
  } catch {
    // Not JSON: said below.
  }
  return 'the service account key must be the JSON file Google gives for a service account key';
}

const TENANT = /^[a-z0-9][a-z0-9.-]*$/i;
const HOST = /^[a-z0-9-]+(\.[a-z0-9-]+)+$/i;

/** A list typed as text: commas, semicolons or spaces between, repeats dropped. */
export const splitList = (text) => [...new Set(String(text ?? '').split(/[\s,;]+/).map((x) => x.trim()).filter(Boolean))];

const LOOPBACK = /^(localhost|127(\.\d{1,3}){3}|\[::1\])$/i;

/** What is wrong with an issuer URL, or "". HTTPS, or plain HTTP on this machine. */
export function issuerProblem(issuer) {
  const v = (issuer ?? '').trim();
  if (!v) return 'enter the issuer URL';
  if (v.includes('<') || v.includes('>')) return 'put your tenant ID in the issuer URL';
  let u;
  try {
    u = new URL(v);
  } catch {
    return `the issuer must be a URL, such as ${ENTRA_ISSUER}`;
  }
  if (u.search || u.hash) return 'the issuer URL must not have a query or fragment';
  if (u.protocol === 'https:' || (u.protocol === 'http:' && LOOPBACK.test(u.hostname))) return '';
  return 'the issuer URL must start with https://';
}

/**
 * checkProvider lists what is wrong with the provider form. groups and
 * groupRoles are the mapping rows' values, in order; others are the
 * other providers, whose names it must not take.
 */
export function checkProvider(v, others = []) {
  const out = [...checkText('a name', v.name, MAX_PROVIDER_NAME)];
  const name = (v.name ?? '').trim().toLowerCase();
  if (name && others.some((p) => p.name.toLowerCase() === name)) out.push(`a provider is already called ${v.name.trim()}`);
  out.push(...checkVendor(v));
  const issuer = issuerOf(v);
  if (issuer.length > MAX_ISSUER) out.push(`the issuer URL must be at most ${MAX_ISSUER} characters`);
  const client = (v.clientId ?? '').trim();
  if (!client) out.push('enter the client ID');
  else if (client.length > MAX_CLIENT_ID || /\s/.test(client)) out.push(`the client ID must be one word of at most ${MAX_CLIENT_ID} characters`);
  if ((v.clientSecret ?? '').length > MAX_CLIENT_SECRET) out.push(`the client secret must be at most ${MAX_CLIENT_SECRET} characters`);
  for (const d of splitList(v.domains)) {
    if (!/^@?[^\s@]+\.[^\s@]+$/.test(d)) out.push(`${d} is not an email domain, such as example.com`);
  }
  (v.groups ?? []).forEach((g, i) => {
    const group = g.trim();
    const role = v.groupRoles?.[i] ?? '';
    if (!group && !role) return; // an empty row is ignored
    if (!group) out.push('name the group for each mapping, or remove the row');
    else if (group.length > MAX_GROUP) out.push(`a group must be at most ${MAX_GROUP} characters`);
    if (!role) out.push(`choose the role group ${group || 'rows'} gives`);
  });
  return out;
}

/** What is wrong with the fields only one vendor's form has. */
function checkVendor(v) {
  const tenant = (v.tenant ?? '').trim();
  const out = [];
  switch (v.vendor) {
    case 'entra':
      if (!tenant) out.push('enter the Directory (tenant) ID');
      else if (['common', 'organizations', 'consumers'].includes(tenant.toLowerCase())) {
        out.push(`use your own tenant's ID, not ${tenant}: that would let in accounts from any organisation`);
      } else if (!TENANT.test(tenant)) out.push('the tenant ID is a GUID, such as 72f988bf-86f1-41af-91ab-2d7cd011db47');
      break;
    case 'okta': {
      const host = (v.oktaDomain ?? '').trim().replace(/^https?:\/\//i, '').replace(/\/.*$/, '');
      if (!host) out.push('enter your Okta domain');
      else if (!HOST.test(host)) out.push('the Okta domain is a host name, such as example.okta.com');
      if (v.oktaServer && !/^[a-z0-9]+$/i.test(v.oktaServer.trim())) out.push('the authorization server ID is one word, such as default');
      break;
    }
    case 'google':
      if (!splitList(v.domains).length && (v.createUsers === 'on' || v.linkByEmail === 'on')) {
        out.push('name your Google Workspace domains: otherwise anyone with a Google account could sign in');
      }
      if ((v.directoryKey ?? '').trim()) {
        const problem = directoryKeyProblem(v.directoryKey.trim());
        if (problem) out.push(problem);
      }
      break;
    default: {
      const problem = issuerProblem(v.issuer);
      if (problem) out.push(problem);
    }
  }
  return out;
}

/**
 * providerInput is the form's values as the API takes them. A blank
 * secret is left out, which keeps the stored one.
 */
export function providerInput(v) {
  const on = (x) => x === 'on' || x === true;
  const groupRoles = (v.groups ?? []).map((g, i) => ({ group: g.trim(), role: v.groupRoles?.[i] ?? '' }))
    .filter((m) => m.group && m.role);
  const claims = Object.fromEntries([['email', v.emailClaim], ['name', v.nameClaim], ['groups', v.groupsClaim]]
    .map(([k, c]) => [k, (c ?? '').trim()]).filter(([, c]) => c));
  const vendor = VENDORS[v.vendor] ? v.vendor : 'oidc';
  const issuer = issuerOf({ ...v, vendor });
  const typed = splitList(v.scopes);
  const scopes = typed.length ? typed : vendorScopes(vendor, issuer);
  const key = (v.directoryKey ?? '').trim();
  return {
    vendor, name: v.name.trim(), issuer, clientId: v.clientId.trim(),
    ...(v.clientSecret ? { clientSecret: v.clientSecret } : {}),
    ...(vendor === 'google' ? { googleGroups: on(v.googleGroups) } : {}),
    ...(vendor === 'google' && key ? { directoryKey: key } : {}),
    enabled: on(v.enabled), createUsers: on(v.createUsers), linkByEmail: on(v.linkByEmail),
    domains: splitList(v.domains).map((d) => d.replace(/^@/, '').toLowerCase()),
    defaultRoles: v.defaultRoles ?? [], groupRoles,
    ...(scopes.length ? { scopes } : {}),
    ...(Object.keys(claims).length ? { claims } : {}),
  };
}

/** A provider's badge: on the sign-in page, or off. */
export function providerState(p) {
  if (!p.enabled) return { label: 'Off', tone: 'hollow' };
  return { label: 'On', tone: 'ok' };
}

// ---- the audit log and event subscriptions. The limits match
// internal/events/core.

export const EVENTS_PAGE = 50;
export const MAX_SUBSCRIPTION_URL = 2000;
export const MAX_SUBSCRIPTION_DESCRIPTION = 200;
export const MAX_SUBSCRIPTION_TYPES = 100;
/** How long a rotated secret keeps signing; the server's word, said in the dialog. */
export const PREVIOUS_SECRET_HOURS = 24;

/** The areas events come from, in the order the pickers list them. */
export const EVENT_AREAS = { identity: 'Access', places: 'Places', floorplans: 'Floor plans', events: 'Event subscriptions' };

export const areaLabel = (area) => EVENT_AREAS[area] ?? capitalWords(area ?? '');
const areaOf = (type) => String(type ?? '').split('.')[1] ?? '';
const capitalWords = (text) => (text ? text[0].toUpperCase() + text.slice(1) : '');

/**
 * eventTypeLabel names a type in words: spaceweave.identity.group.member_removed.v1
 * is "Group member removed". Its version is left out, as is its area, which
 * the picker's group heading says.
 */
export function eventTypeLabel(type) {
  const parts = String(type ?? '').split('.');
  if (parts[0] !== 'spaceweave' || parts.length < 3) return String(type ?? '');
  const rest = parts.slice(2);
  if (/^v\d+$/.test(rest[rest.length - 1])) rest.pop();
  return capitalWords(rest.join(' ').replace(/_/g, ' '));
}

/** The catalogue grouped by area, the known areas first, each type in name order. */
export function eventTypesByArea(types) {
  const by = new Map(Object.keys(EVENT_AREAS).map((a) => [a, []]));
  for (const t of types ?? []) {
    if (!by.has(t.area)) by.set(t.area, []);
    by.get(t.area).push(t);
  }
  const known = Object.keys(EVENT_AREAS);
  return [...by]
    .filter(([, list]) => list.length)
    .sort(([a], [b]) => {
      const ia = known.indexOf(a);
      const ib = known.indexOf(b);
      return (ia < 0 ? known.length : ia) - (ib < 0 ? known.length : ib) || a.localeCompare(b);
    })
    .map(([area, list]) => ({
      area, label: areaLabel(area), pattern: `spaceweave.${area}.*`, prefix: `spaceweave.${area}.`,
      types: [...list].sort((x, y) => eventTypeLabel(x.type).localeCompare(eventTypeLabel(y.type)) || x.type.localeCompare(y.type)),
    }));
}

/** What a subscription's event-type pattern sends, in words. */
export function patternLabel(pattern) {
  if (pattern === '*') return 'Every event';
  const area = /^spaceweave\.([^.]+)\.\*$/.exec(pattern ?? '')?.[1];
  if (area) return `Everything in ${areaLabel(area)}`;
  return eventTypeLabel(pattern);
}

/**
 * normalisePatterns is the event types a subscription is saved with: once
 * every event is chosen nothing else matters, and a type is dropped when
 * its whole area is chosen.
 */
export function normalisePatterns(patterns) {
  const list = [...new Set((patterns ?? []).map((p) => String(p).trim()).filter(Boolean))];
  if (list.includes('*')) return ['*'];
  const areas = new Set(list.filter((p) => p.endsWith('.*')).map(areaOf));
  return list.filter((p) => p.endsWith('.*') || !areas.has(areaOf(p)));
}

/** The words for an event's sign-in method; one the page doesn't know is shown as it comes. */
export const AUTH_METHODS = {
  session: 'Signed in, in a browser',
  password: 'Password',
  sso: 'Single sign-on',
  'personal-token': 'Personal token',
  'application-token': 'Application token',
  'setup-code': 'Setup code',
  'invite-code': 'Invitation code',
  'reset-code': 'Password reset code',
  'server-console': "The server's console",
  anonymous: 'Not signed in',
  system: 'Spaceweave itself',
};

export const authMethodText = (method) => (method ? AUTH_METHODS[method] ?? capitalWords(method.replace(/[-_]/g, ' ')) : 'Not recorded');

/** fieldLabel turns a data key such as sessionIdleMinutes into "Session idle minutes". */
export function fieldLabel(key) {
  const words = String(key).replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/[_-]+/g, ' ').toLowerCase();
  return capitalWords(words);
}

/** valueText shows one value of a change: lists joined, nothing as a dash. */
export function valueText(value) {
  if (value === undefined || value === null || value === '') return '—';
  if (typeof value === 'boolean') return value ? 'Yes' : 'No';
  if (Array.isArray(value) && value.every((v) => typeof v !== 'object')) return value.length ? value.join(', ') : '—';
  if (typeof value === 'object') return JSON.stringify(value);
  return String(value);
}

/**
 * changes reads an update's before and after: data.previous holds the
 * earlier value of each field that changed, and data the new one. A field
 * the change removed has no new value.
 */
export function changes(data) {
  const previous = data?.previous;
  if (!previous || typeof previous !== 'object' || Array.isArray(previous)) return [];
  return Object.keys(previous).map((key) => ({ key, label: fieldLabel(key), before: previous[key], after: data[key] }));
}

/** The audit log's time ranges; each but custom and any time reaches back from now. */
export const TIME_RANGES = [
  { id: 'hour', label: 'Last hour', ms: 3600e3 },
  { id: 'day', label: 'Last 24 hours', ms: 24 * 3600e3 },
  { id: 'week', label: 'Last 7 days', ms: 7 * 24 * 3600e3 },
  { id: 'all', label: 'Any time' },
  { id: 'custom', label: 'Between…' },
];

const isoOf = (local) => {
  if (!local) return undefined;
  const t = new Date(local);
  return Number.isNaN(t.getTime()) ? undefined : t.toISOString();
};

/** What is wrong with the audit log's filters, or "". */
export function eventFilterProblem({ range, since, until }) {
  if (range !== 'custom') return '';
  if (since && !isoOf(since)) return 'the start of the range is not a date and time';
  if (until && !isoOf(until)) return 'the end of the range is not a date and time';
  if (since && until && isoOf(since) >= isoOf(until)) return 'the end of the range must come after its start';
  return '';
}

/**
 * eventQuery is the audit log's filters as GET /operator/v1/events takes
 * them. since and until are the form's local times; now is when the page
 * asks, so "last hour" moves with the clock.
 */
export function eventQuery({ type = '', actor = '', subject = '', range = 'all', since = '', until = '' } = {}, { cursor, limit = EVENTS_PAGE, now = Date.now() } = {}) {
  const q = { limit };
  if (type) q.type = type;
  if (actor.trim()) q.actor = actor.trim();
  if (subject.trim()) q.subject = subject.trim();
  const back = TIME_RANGES.find((r) => r.id === range)?.ms;
  if (back) q.since = new Date(now - back).toISOString();
  if (range === 'custom') {
    if (isoOf(since)) q.since = isoOf(since);
    if (isoOf(until)) q.until = isoOf(until);
  }
  if (cursor) q.cursor = cursor;
  return q;
}

/** The actor references the "who" picker offers: people, application tokens and Spaceweave itself. */
export function actorChoices({ users = [], tokens = [] } = {}) {
  return [
    ...users.map((u) => ({ ref: `user/${u.id}`, label: u.email ? `${u.name} (${u.email})` : u.name, group: 'People' })),
    ...tokens.map((t) => ({ ref: `token/${t.id}`, label: t.name, group: 'Application tokens' })),
    { ref: 'system', label: 'Spaceweave itself', group: 'Other' },
  ];
}

/** A subscription's badge: on, failing, or off and why. */
export function subscriptionState(s) {
  if (!s.enabled && s.disabledReason === 'failing') return { label: 'Turned off: failing', tone: 'bad' };
  if (!s.enabled) return { label: 'Off', tone: 'hollow' };
  if (s.failingSince) return { label: 'Failing', tone: 'warn' };
  return { label: 'On', tone: 'ok' };
}

export const DELIVERY_STATES = {
  pending: { label: 'Waiting', tone: 'info' },
  retrying: { label: 'Retrying', tone: 'warn' },
  succeeded: { label: 'Delivered', tone: 'ok' },
  failed: { label: 'Failed', tone: 'bad' },
};

export const deliveryState = (status) => DELIVERY_STATES[status] ?? { label: capitalWords(status ?? ''), tone: '' };

/** The latest attempt of a delivery, or null before its first. */
export const lastAttempt = (d) => (d?.attemptLog?.length ? d.attemptLog[d.attemptLog.length - 1] : null);

/** What the receiver answered to one attempt. */
export function answerText(a) {
  if (!a) return '—';
  if (a.status) return `${a.status}`;
  return a.error ? 'No answer' : '—';
}

/** What is wrong with a subscription's URL, or "". HTTPS, or plain HTTP on this machine. */
export function subscriptionUrlProblem(url) {
  const v = (url ?? '').trim();
  if (!v) return 'enter the URL to send events to';
  if (v.length > MAX_SUBSCRIPTION_URL) return `the URL must be at most ${MAX_SUBSCRIPTION_URL} characters`;
  let u;
  try {
    u = new URL(v);
  } catch {
    return 'the URL must be a full address, such as https://example.com/spaceweave-events';
  }
  if (u.username || u.password) return 'the URL must not hold a user name or password; the signing secret proves where events come from';
  if (u.protocol === 'https:' || (u.protocol === 'http:' && LOOPBACK.test(u.hostname))) return '';
  return 'the URL must start with https://, or http:// for this machine';
}

/** Problems with a subscription form, in the server's words. */
export function checkSubscription({ url, description, eventTypes }) {
  const out = [];
  const problem = subscriptionUrlProblem(url);
  if (problem) out.push(problem);
  out.push(...checkText('the description', description, MAX_SUBSCRIPTION_DESCRIPTION, { required: false }));
  const patterns = normalisePatterns(eventTypes);
  if (!patterns.length) out.push('choose at least one kind of event to send');
  else if (patterns.length > MAX_SUBSCRIPTION_TYPES) out.push(`choose at most ${MAX_SUBSCRIPTION_TYPES} kinds of event, or whole areas`);
  return out;
}

/** A subscription form's values as the API takes them. */
export function subscriptionInput({ url, description, enabled }, eventTypes) {
  return {
    url: url.trim(),
    description: (description ?? '').trim(),
    eventTypes: normalisePatterns(eventTypes),
    enabled: enabled === 'on' || enabled === true,
  };
}
