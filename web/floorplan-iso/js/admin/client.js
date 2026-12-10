// Client for the operator API's administration routes. The browser's session
// cookie says who is asking; every write carries X-Spaceweave, without which
// the server refuses a cookie's write. The product API's own client (api.js)
// is used for the floor plans themselves.
import { ApiError, REQUEST_HEADER } from '../api.js';

export const OPERATOR_ROOT = '/operator/v1/';

const seg = encodeURIComponent;

/** onSignedOut is called on a 401: the session ended while the page was open. */
export function createAdminClient(fetchImpl = globalThis.fetch, { onSignedOut } = {}) {
  async function call(path, { method = 'GET', body, basedOn, query = {} } = {}) {
    const params = new URLSearchParams();
    if (basedOn != null) params.set('basedOn', String(basedOn));
    for (const [k, v] of Object.entries(query)) if (v != null && v !== '') params.set(k, String(v));
    const qs = params.size ? `?${params}` : '';
    const headers = {};
    if (method !== 'GET') headers[REQUEST_HEADER] = '1';
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    const res = await fetchImpl(`${OPERATOR_ROOT}${path}${qs}`, {
      method, headers, cache: 'no-store', credentials: 'same-origin', body: body === undefined ? undefined : JSON.stringify(body),
    });
    if (res.status === 401 && onSignedOut) onSignedOut();
    if (res.status === 204) return null;
    let reply = {};
    try {
      reply = await res.json();
    } catch { /* not JSON: a proxy's error page */ }
    if (!res.ok) throw new ApiError(reply?.detail || reply?.title || `HTTP ${res.status}`, res.status, reply);
    return reply;
  }
  return {
    dashboard: (siteId) => call('dashboard', { query: { siteId } }),
    dashboardItems: (cardId, { bucket, siteId, cursor } = {}) => call(`dashboard/cards/${seg(cardId)}/items`, { query: { bucket, siteId, cursor } }),
    dashboardView: () => call('dashboard/view'),
    saveDashboardView: (basedOn, layout) => call('dashboard/view', { method: 'PUT', basedOn, body: layout }),
    resetDashboardView: (basedOn) => call('dashboard/view', { method: 'DELETE', basedOn }),

    places: () => call('places'),
    updateOrganisation: (basedOn, input) => call('organisation', { method: 'PUT', basedOn, body: input }),
    createSite: (input) => call('sites', { method: 'POST', body: input }),
    updateSite: (id, basedOn, input) => call(`sites/${seg(id)}`, { method: 'PUT', basedOn, body: input }),
    deleteSite: (id, basedOn) => call(`sites/${seg(id)}`, { method: 'DELETE', basedOn }),
    createBuilding: (siteId, input) => call(`sites/${seg(siteId)}/buildings`, { method: 'POST', body: input }),
    updateBuilding: (id, basedOn, input) => call(`buildings/${seg(id)}`, { method: 'PUT', basedOn, body: input }),
    deleteBuilding: (id, basedOn) => call(`buildings/${seg(id)}`, { method: 'DELETE', basedOn }),
    createFloor: (buildingId, input) => call(`buildings/${seg(buildingId)}/floors`, { method: 'POST', body: input }),
    updateFloor: (id, basedOn, input) => call(`floors/${seg(id)}`, { method: 'PUT', basedOn, body: input }),
    deleteFloor: (id, basedOn) => call(`floors/${seg(id)}`, { method: 'DELETE', basedOn }),
    assignPlan: (floorId, basedOn, planId, current = false) => call(`floors/${seg(floorId)}/plans/${seg(planId)}`, {
      method: 'PUT', basedOn, query: current ? { current: true } : {},
    }),
    unassignPlan: (floorId, basedOn, planId) => call(`floors/${seg(floorId)}/plans/${seg(planId)}`, { method: 'DELETE', basedOn }),

    // Access: people, groups, application tokens, single sign-on and the sign-in settings.
    users: ({ q, status, start, count } = {}) => call('users', { query: { q, status, start, count } }),
    user: (id) => call(`users/${seg(id)}`),
    inviteUser: (input) => call('users', { method: 'POST', body: input }),
    updateUser: (id, basedOn, input) => call(`users/${seg(id)}`, { method: 'PATCH', basedOn, body: input }),
    resetPassword: (id) => call(`users/${seg(id)}/password-reset`, { method: 'POST' }),
    groups: () => call('groups'),
    createGroup: (input) => call('groups', { method: 'POST', body: input }),
    updateGroup: (id, basedOn, input) => call(`groups/${seg(id)}`, { method: 'PUT', basedOn, body: input }),
    deleteGroup: (id, basedOn) => call(`groups/${seg(id)}`, { method: 'DELETE', basedOn }),
    groupMembers: (id) => call(`groups/${seg(id)}/members`),
    addGroupMembers: (id, userIds) => call(`groups/${seg(id)}/members`, { method: 'POST', body: { userIds } }),
    removeGroupMember: (id, userId) => call(`groups/${seg(id)}/members/${seg(userId)}`, { method: 'DELETE' }),
    applicationTokens: () => call('application-tokens'),
    createApplicationToken: (input) => call('application-tokens', { method: 'POST', body: input }),
    revokeApplicationToken: (id) => call(`application-tokens/${seg(id)}`, { method: 'DELETE' }),
    accessSettings: () => call('access-settings'),
    updateAccessSettings: (basedOn, input) => call('access-settings', { method: 'PUT', basedOn, body: input }),

    // The audit log, the event catalogue and event subscriptions.
    events: ({ type, actor, subject, since, until, cursor, limit } = {}) => call('events', { query: { type, actor, subject, since, until, cursor, limit } }),
    eventTypes: () => call('event-types'),
    eventSubscriptions: () => call('event-subscriptions'),
    eventSubscription: (id) => call(`event-subscriptions/${seg(id)}`),
    createEventSubscription: (input) => call('event-subscriptions', { method: 'POST', body: input }),
    updateEventSubscription: (id, basedOn, input) => call(`event-subscriptions/${seg(id)}`, { method: 'PUT', basedOn, body: input }),
    deleteEventSubscription: (id) => call(`event-subscriptions/${seg(id)}`, { method: 'DELETE' }),
    rotateEventSubscriptionSecret: (id) => call(`event-subscriptions/${seg(id)}/secret`, { method: 'POST' }),
    testEventSubscription: (id) => call(`event-subscriptions/${seg(id)}/test`, { method: 'POST' }),
    eventDeliveries: (id) => call(`event-subscriptions/${seg(id)}/deliveries`),
    redeliverEvent: (id, deliveryId) => call(`event-subscriptions/${seg(id)}/deliveries/${seg(deliveryId)}/redeliver`, { method: 'POST' }),

    // Single sign-on providers.
    providers: () => call('identity-providers'),
    createProvider: (input) => call('identity-providers', { method: 'POST', body: input }),
    updateProvider: (id, basedOn, input) => call(`identity-providers/${seg(id)}`, { method: 'PUT', basedOn, body: input }),
    deleteProvider: (id, basedOn) => call(`identity-providers/${seg(id)}`, { method: 'DELETE', basedOn }),
    checkProvider: (id) => call(`identity-providers/${seg(id)}/check`, { method: 'POST' }),

    // Policies, as IAM has them: managed policies and their versions,
    // what each principal holds, and the guardrails over places.
    policies: ({ type, kind } = {}) => call('policies', { query: { type, kind } }),
    policy: (id) => call(`policies/${seg(id)}`),
    createPolicy: (input) => call('policies', { method: 'POST', body: input }),
    deletePolicy: (id) => call(`policies/${seg(id)}`, { method: 'DELETE' }),
    policyVersions: (id) => call(`policies/${seg(id)}/versions`),
    policyVersion: (id, version) => call(`policies/${seg(id)}/versions/${seg(version)}`),
    createPolicyVersion: (id, document, setAsDefault) => call(`policies/${seg(id)}/versions`, { method: 'POST', body: { document, setAsDefault } }),
    deletePolicyVersion: (id, version) => call(`policies/${seg(id)}/versions/${seg(version)}`, { method: 'DELETE' }),
    setDefaultPolicyVersion: (id, version) => call(`policies/${seg(id)}/default-version`, { method: 'PUT', body: { version } }),
    policyEntities: (id) => call(`policies/${seg(id)}/entities`),
    validatePolicy: (document, kind) => call('policy-validation', { method: 'POST', body: { document, ...(kind ? { kind } : {}) } }),
    permissions: (type, id) => call(`principals/${seg(type)}/${seg(id)}/permissions`),
    attachPolicy: (type, id, policyId) => call(`principals/${seg(type)}/${seg(id)}/attached-policies/${seg(policyId)}`, { method: 'PUT' }),
    detachPolicy: (type, id, policyId) => call(`principals/${seg(type)}/${seg(id)}/attached-policies/${seg(policyId)}`, { method: 'DELETE' }),
    putInlinePolicy: (type, id, name, document) => call(`principals/${seg(type)}/${seg(id)}/inline-policies/${seg(name)}`, { method: 'PUT', body: { document } }),
    deleteInlinePolicy: (type, id, name) => call(`principals/${seg(type)}/${seg(id)}/inline-policies/${seg(name)}`, { method: 'DELETE' }),
    putBoundary: (type, id, policyId) => call(`principals/${seg(type)}/${seg(id)}/permissions-boundary`, { method: 'PUT', body: { policyId } }),
    deleteBoundary: (type, id) => call(`principals/${seg(type)}/${seg(id)}/permissions-boundary`, { method: 'DELETE' }),
    lastAccessed: (type, id) => call(`principals/${seg(type)}/${seg(id)}/last-accessed`),
    guardrails: () => call('guardrails'),
    attachGuardrail: (policyId, target) => call('guardrails', { method: 'POST', body: { policyId, target } }),
    detachGuardrail: (policyId, target) => call(`guardrails/${seg(policyId)}`, { method: 'DELETE', query: { target } }),
  };
}
