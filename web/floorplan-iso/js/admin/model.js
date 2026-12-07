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
export function filterPlans(plans, index, { query = '', groups = new Set(), placement = new Set() } = {}) {
  const placed = floorsOfPlans(index);
  const q = query.trim().toLowerCase();
  return plans
    .filter((p) => !q || `${p.title ?? ''} ${p.id}`.toLowerCase().includes(q))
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

/**
 * The admin sections a person may open, in sidebar order. Places need
 * places.manage and Access needs identity.manage; everyone signed in may
 * keep their own tokens when they hold tokens.own.
 */
export function sectionsFor(me) {
  const out = [];
  if (can(me, 'places.manage')) out.push('overview', 'places', 'plans', 'organisation');
  if (can(me, 'identity.manage')) out.push('users', 'roles', 'access', 'api-tokens', 'sso', 'sign-in', 'audit');
  if (can(me, 'tokens.own')) out.push('tokens');
  return out;
}

/** Where a person lands: the first section they may open. */
export const homeFor = (me) => sectionsFor(me).find((s) => s !== 'places') ?? 'none';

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

export function checkRole({ name, description, capabilities }, others = []) {
  const out = [...checkText('a name', name, MAX_ROLE_NAME), ...checkText('the description', description, MAX_DESCRIPTION, { required: false })];
  if (others.some((r) => r.name.trim().toLowerCase() === (name ?? '').trim().toLowerCase())) out.push('another role has that name');
  if (!capabilities?.length) out.push('choose at least one capability');
  return out;
}

/** days is the form's text: blank for a token that never expires. */
export function checkToken({ name, days, capabilities }, { application = false } = {}) {
  const out = checkText('a name', name, MAX_TOKEN_NAME);
  if (days !== '' && days != null) {
    const n = Number(days);
    if (!Number.isInteger(n) || n < 1 || n > MAX_TOKEN_DAYS) out.push(`a token lasts from 1 to ${MAX_TOKEN_DAYS} days, or leave it blank for no end`);
  }
  if (application && !capabilities?.length) out.push('choose at least one capability');
  return out;
}

/** A token form's values as the API's request. */
export function tokenInput({ name, days, capabilities }, { application = false } = {}) {
  return {
    name: name.trim(),
    ...(days !== '' && days != null ? { expiresInDays: Number(days) } : {}),
    ...(application ? { capabilities } : {}),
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

// ---- role assignments

/** The scope a place is stored as: "org", or "<kind>:<id>". */
export const scopeKey = (place) => (!place || place.kind === 'organisation' ? 'org' : `${place.kind}:${place.id}`);

/** The place a scope key names. */
export function placeOf(key) {
  if (!key || key === 'org') return { kind: 'organisation', id: 'default' };
  const i = key.indexOf(':');
  return { kind: key.slice(0, i), id: key.slice(i + 1) };
}

/**
 * Every place a role can be held at, top down, each with its path, for a
 * picker and for naming a scope in a list. Places the tree no longer has
 * are named by scopeLabel.
 */
export function scopeOptions(places) {
  const out = [{ key: 'org', label: 'Organisation (everywhere)', depth: 0 }];
  for (const s of places?.sites ?? []) {
    out.push({ key: `site:${s.id}`, label: s.name, depth: 1 });
    for (const b of s.buildings ?? []) {
      out.push({ key: `building:${b.id}`, label: `${s.name} › ${b.name}`, depth: 2 });
      for (const f of b.floors ?? []) out.push({ key: `floor:${f.id}`, label: `${s.name} › ${b.name} › ${f.name}`, depth: 3 });
    }
  }
  return out;
}

export function scopeLabel(place, options) {
  const key = scopeKey(place);
  return options.find((o) => o.key === key)?.label ?? `${place.kind} ${place.id} (no longer exists)`;
}

/** Whether an assignment is in force now, coming, or over. */
export function assignmentState(a, now = Date.now()) {
  if (a.validFrom && Date.parse(a.validFrom) > now) return { label: 'Starts later', tone: 'info' };
  if (a.validUntil && Date.parse(a.validUntil) <= now) return { label: 'Ended', tone: 'bad' };
  if (a.validUntil) return { label: 'Until a date', tone: 'warn' };
  return { label: 'In force', tone: 'ok' };
}

export function checkAssignment({ principalType, principalId, roleId, validFrom, validUntil }) {
  const p = [];
  if (!['user', 'group', 'application'].includes(principalType)) p.push('choose who gets the role');
  if (!(principalId ?? '').trim()) p.push(principalType === 'group' ? 'enter or choose a group' : 'choose who gets the role');
  if (!roleId) p.push('choose a role');
  if (validFrom && validUntil && Date.parse(validUntil) <= Date.parse(validFrom)) p.push('the end must be after the start');
  if (validUntil && Date.parse(validUntil) <= Date.now()) p.push('the end must be in the future');
  return p;
}

/** Org-only capabilities can't be held at a site, building or floor. */
export const ORG_ONLY = ['identity.manage', 'branding.manage', 'system.view', 'tokens.own'];
