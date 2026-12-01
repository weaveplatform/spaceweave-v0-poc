// The admin page's state, kept free of the DOM so it can be tested in Node:
// the places tree, what is selected, which plans are where, and the checks
// a form makes before it sends anything. The limits must match
// internal/workplace/core.

export const MAX_NAME = 80;
export const MAX_ADDRESS = 200;
export const MIN_ORDINAL = -20;
export const MAX_ORDINAL = 200;
const REGION = /^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$/;

// Where the token is kept: this tab only, gone when it closes, so
// an admin who walks away from a shared machine leaves nothing behind.
export const TOKEN_KEY = 'spaceweave-operator';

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
  if (err?.status === 401) return { message: 'The token was not accepted. Enter it again.', relock: true };
  if (err?.status === 403) {
    return { message: "This token can't manage places. Use one of someone who can.", relock: true };
  }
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
