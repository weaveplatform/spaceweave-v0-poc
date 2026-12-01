// Client for the operator API's administration routes. Every request carries
// the operator token; the product API's own client (api.js) is used for the
// floor plans themselves.
import { ApiError } from '../api.js';

export const OPERATOR_ROOT = '/operator/v1/';

const seg = encodeURIComponent;

export function createAdminClient(token, fetchImpl = globalThis.fetch) {
  async function call(path, { method = 'GET', body, basedOn, query = {} } = {}) {
    const params = new URLSearchParams();
    if (basedOn != null) params.set('basedOn', String(basedOn));
    for (const [k, v] of Object.entries(query)) params.set(k, String(v));
    const qs = params.size ? `?${params}` : '';
    const headers = { Authorization: `Bearer ${token}` };
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    const res = await fetchImpl(`${OPERATOR_ROOT}${path}${qs}`, {
      method, headers, cache: 'no-store', body: body === undefined ? undefined : JSON.stringify(body),
    });
    if (res.status === 204) return null;
    let reply = {};
    try {
      reply = await res.json();
    } catch { /* not JSON: a proxy's error page */ }
    if (!res.ok) throw new ApiError(reply?.detail || reply?.title || `HTTP ${res.status}`, res.status, reply);
    return reply;
  }
  return {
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
  };
}
