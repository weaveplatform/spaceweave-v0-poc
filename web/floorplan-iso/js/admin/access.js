// What the access views show, worked out without the page: relationships
// read as sentences, paths as the steps that grant something, and the
// choices a grant offers. Every grant is a relationship object#relation@subject;
// the server's paths list the relationships connecting a subject to what
// it may do, from the subject outwards.

export const PLACE_CAPABILITIES = ['plans.view', 'plans.edit', 'plans.review', 'places.manage'];
export const ORGANISATION = 'organisation:default';
// Must match the server's group id rule in internal/identity/core.
const GROUP_ID = /^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$/;

/** parseTuple reads "object#relation@subject", or null for any other step. */
export function parseTuple(text) {
  const at = text.indexOf('@');
  const hash = text.indexOf('#');
  if (at < 0 || hash < 0 || hash > at) return null;
  return { object: text.slice(0, hash), relation: text.slice(hash + 1, at), subject: text.slice(at + 1) };
}

/** tupleText is a relationship as the server writes it. */
export const tupleText = (t) => `${t.object}#${t.relation}@${t.subject}`;

/** names is what labels need: place records by id, people's names by id, plan titles by id. */
export function nodeLabel(node, names = {}) {
  const [obj, rel] = node.split('#');
  const [type, id] = obj.split(':');
  let label;
  if (type === 'organisation') label = names.organisation ?? 'The organisation';
  else if (type === 'user') label = names.people?.get(id) ?? id;
  else if (type === 'application') label = `${names.applications?.get(id) ?? id} (application)`;
  else if (type === 'anonymous') label = 'Anyone not signed in';
  else if (type === 'group') label = `${id} group`;
  else if (type === 'plan') label = names.plans?.get(id) ?? id;
  else label = names.places?.get(id)?.name ?? id;
  if (!rel || (type === 'group' && rel === 'member')) return type === 'group' && rel === 'member' ? `Members of ${label}` : label;
  return `${label} · ${names.relations?.get(rel) ?? rel}`;
}

/** describeStep is one step of a path as a sentence. */
export function describeStep(step, names = {}) {
  const t = parseTuple(step);
  if (!t) {
    const grants = /^(.+) grants (.+)$/.exec(step);
    if (grants) return `${names.relations?.get(grants[1]) ?? grants[1]} includes ${grants[2]}`;
    return step;
  }
  if (t.relation === 'parent') return `${nodeLabel(t.object, names)} is in ${nodeLabel(t.subject, names)}`;
  if (t.relation === 'member') return `${nodeLabel(t.subject, names)} is a member of ${nodeLabel(t.object, names)}`;
  return `${nodeLabel(t.subject, names)} is ${names.relations?.get(t.relation) ?? t.relation} on ${nodeLabel(t.object, names)}`;
}

/** grantOf is the relationship in a path that grants: the last one that is
 * neither membership nor a parent; null for a path through ownership only. */
export function grantOf(path) {
  const tuples = path.map(parseTuple).filter((t) => t && t.relation !== 'parent' && t.relation !== 'member');
  return tuples.at(-1) ?? null;
}

/** how says whether a path is held on object itself or inherited, and from where. */
export function how(path, object) {
  const g = grantOf(path);
  if (!g) return { kind: 'other', from: null };
  return g.object === object ? { kind: 'direct', from: null } : { kind: 'inherited', from: g.object };
}

/** relationsFor are the relations an administrator may grant on type, in schema order. */
export function relationsFor(schema, type) {
  return (schema?.relations ?? []).filter((r) => r.on.includes(type) && r.id !== 'parent' && r.id !== 'owner'
    && !(type === 'organisation' && r.grants.length === 1 && r.id === r.grants[0]));
}

/** groupsOf is every group's members, from the relationships. */
export function groupsOf(relationships) {
  const out = new Map();
  for (const t of relationships ?? []) {
    if (t.relation === 'member' && t.object.startsWith('group:')) {
      const id = t.object.slice('group:'.length);
      if (!out.has(id)) out.set(id, []);
      out.get(id).push(t);
    }
    if (t.subject.startsWith('group:')) {
      const id = t.subject.slice('group:'.length).split('#')[0];
      if (!out.has(id)) out.set(id, []);
    }
  }
  return new Map([...out].sort(([a], [b]) => a.localeCompare(b)));
}

/** expiryOf turns a datetime-local value into an ISO time; '' is no expiry. */
export function expiryOf(value, now = new Date()) {
  if (!value) return { iso: undefined, problems: [] };
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return { iso: undefined, problems: ['enter a valid end date'] };
  if (d <= now) return { iso: undefined, problems: ['the end date must be in the future'] };
  return { iso: d.toISOString(), problems: [] };
}

/** checkGrant lists what is wrong with a relationship before it is sent. */
export function checkGrant({ object, relation, subject }) {
  const problems = [];
  if (!object) problems.push('choose where');
  if (!relation) problems.push('choose a relation');
  if (!subject) problems.push('choose who');
  if (subject?.startsWith('group:')) {
    const id = subject.slice('group:'.length).split('#')[0];
    if (!GROUP_ID.test(id)) problems.push('a group name is lower-case letters, digits and dashes, at most 40');
  }
  return problems;
}

/** groupSubject is the subject meaning everyone in group id. */
export const groupSubject = (id) => `group:${id}#member`;

/** placeObject is a place or plan's object: "site:<id>" and so on. */
export const placeObject = (kind, id) => (kind === 'organisation' ? ORGANISATION : `${kind}:${id}`);

/** expiresSoon is whether a relationship ends within a day of now. */
export const expiresSoon = (t, now = Date.now()) => Boolean(t.validUntil) && new Date(t.validUntil).getTime() - now < 86_400_000;
