import { detailOf, eventQuery, may } from './model.js';

export const PEOPLE_PAGE_SIZE = 25;

export function peoplePageStart(total, start) {
  return Math.min(start, Math.floor(Math.max(0, total - 1) / PEOPLE_PAGE_SIZE) * PEOPLE_PAGE_SIZE);
}

export async function readPeople(client, { query, status, start }) {
  const request = { q: query, status, start, count: PEOPLE_PAGE_SIZE };
  const page = await client.users(request);
  const validStart = peoplePageStart(page.total, start);
  return {
    start: validStart,
    users: start === validStart ? page : await client.users({ ...request, start: validStart }),
    query, status,
  };
}

export async function readAccessSection(route, { client, api, person, access, events }) {
  const optional = async (action, load) => {
    if (!may(person, action)) return null;
    try { return await load(); } catch { return null; }
  };
  const roles = () => optional('identity:ListGroups', () => client.groups());
  const kinds = () => events.types ?? optional('events:ListEventTypes', async () => (await client.eventTypes()).eventTypes);
  const permissions = (detail) => optional('identity:ListPrincipalPolicies', () => client.permissions(detail.kind, detail.id));
  const advisor = (detail) => optional('identity:GetServiceLastAccessedDetails', async () => (await client.lastAccessed(detail.kind, detail.id)).accessed);
  const detail = detailOf(route.id);
  if (detail) {
    const { id, kind } = detail;
    if (kind === 'webhook') {
      const [subscription, deliveries, types] = await Promise.all([
        client.eventSubscription(id),
        optional('events:ListDeliveries', async () => (await client.eventDeliveries(id)).deliveries),
        kinds(),
      ]);
      return { events: { subscription, deliveries, types } };
    }
    if (kind === 'policy') {
      const [policy, versions, entities] = await Promise.all([
        client.policy(id),
        optional('identity:GetPolicyVersion', async () => (await client.policyVersions(id)).versions),
        optional('identity:ListEntitiesForPolicy', async () => (await client.policyEntities(id)).entities),
      ]);
      return { iam: { policy, versions, entities } };
    }
    if (kind === 'token') {
      const [perms, accessed] = await Promise.all([client.permissions(kind, id), advisor(detail)]);
      return { iam: { permissions: perms, accessed } };
    }
    const [record, perms, accessed, groupIndex] = await Promise.all([
      kind === 'user' ? client.user(id) : client.groupMembers(id), permissions(detail), advisor(detail), roles(),
    ]);
    return {
      access: { roles: groupIndex },
      iam: { permissions: perms, accessed, ...(kind === 'user' ? { user: record } : { members: record.members }) },
    };
  }

  switch (route.id) {
    case 'users': {
      const [page, groupIndex] = await Promise.all([readPeople(client, access), roles()]);
      return { access: { ...page, roles: groupIndex } };
    }
    case 'groups':
      return { access: { roles: await client.groups() } };
    case 'api-tokens':
      return { access: { tokens: (await client.applicationTokens()).tokens } };
    case 'policies':
      return { iam: { policies: (await client.policies()).policies } };
    case 'guardrails': {
      const [bindings, policies] = await Promise.all([
        client.guardrails(), optional('identity:ListPolicies', async () => (await client.policies({ kind: 'guardrail' })).policies),
      ]);
      return { iam: { guardrails: bindings.guardrails, policies } };
    }
    case 'sso': {
      const [providers, groupIndex] = await Promise.all([client.providers(), roles()]);
      return { access: { providers: providers.providers, roles: groupIndex } };
    }
    case 'sign-in':
      return { access: { settings: await client.accessSettings() } };
    case 'audit': {
      const [page, types, users, tokens] = await Promise.all([
        client.events(eventQuery(events.filters)), kinds(),
        optional('identity:ListUsers', async () => (await client.users({ count: 200 })).users),
        optional('identity:ListApplicationTokens', async () => (await client.applicationTokens()).tokens),
      ]);
      return { events: { items: page.events, next: page.next ?? null, types, auditUsers: users, auditTokens: tokens } };
    }
    case 'webhooks': {
      const [list, types] = await Promise.all([client.eventSubscriptions(), kinds()]);
      return { events: { subscriptions: list.subscriptions, types } };
    }
    case 'tokens':
      return { access: { mine: (await api.myTokens()).tokens } };
  }
}
