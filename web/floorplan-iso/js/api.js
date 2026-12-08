// Client for the supported product REST API. A plain static viewer has no
// /api/v1/info route; callers may explicitly detect that 404 before using files.
export const API_ROOT = '/api/v1/';

// Must match the HTTP adapter. A page on another origin can't send this
// header without a CORS preflight, which the local server never approves.
export const REQUEST_HEADER = 'X-Spaceweave';

export class ApiError extends Error {
  constructor(message, status, problem = {}) {
    super(message);
    this.status = status;
    this.problem = problem;
  }
}

const floorplanPath = id => `floorplans/${encodeURIComponent(id)}`;
export const artifactUrl = (id, artifact) => `${API_ROOT}${floorplanPath(id)}/artifacts/${encodeURIComponent(artifact)}`;
export const fileUrl = (id, sha) => `${API_ROOT}${floorplanPath(id)}/files/${encodeURIComponent(sha)}`;

const json = (body) => ({ method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });

/**
 * createApi's onSignedOut is called when the server answers 401: the
 * session ended, or the person was disabled. Pages pass one that sends the
 * browser to sign in; the sign-in pages themselves don't, since a 401 there
 * is a wrong password.
 */
export function createApi(fetchImpl = globalThis.fetch, { onSignedOut } = {}) {
  async function call(path, init = {}) {
    const writes = init.method && !['GET', 'HEAD'].includes(init.method);
    const headers = writes ? { [REQUEST_HEADER]: '1', ...init.headers } : init.headers;
    const res = await fetchImpl(`${API_ROOT}${path}`, { cache: 'no-store', credentials: 'same-origin', ...init, headers });
    let body = {};
    try {
      body = await res.json();
    } catch { /* A static server's 404 page is HTML. */ }
    if (res.status === 401 && onSignedOut) onSignedOut();
    if (!res.ok) throw new ApiError(body?.detail || body?.title || `HTTP ${res.status}`, res.status, body);
    return body;
  }
  return {
    setupState: () => call('setup'),
    signInOptions: () => call('sign-in-options'),
    setUp: (input) => call('setup', json(input)),
    signIn: (email, password) => call('session', json({ email, password })),
    signOut: () => call('session', { method: 'DELETE' }),
    acceptInvitation: (input) => call('invitations/accept', json(input)),
    me: () => call('me'),
    myTokens: () => call('me/tokens'),
    createMyToken: (input) => call('me/tokens', json(input)),
    revokeMyToken: (id) => call(`me/tokens/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    info: () => call('info'),
    // Policies: the action catalogue, what the caller may do to one plan,
    // and the simulator.
    actions: () => call('actions'),
    permissions: id => call(`${floorplanPath(id)}/permissions`),
    simulate: (input) => call('policy-simulator', json(input)),
    list({ limit = 200, cursor } = {}) {
      const query = new URLSearchParams({ limit: String(limit) });
      if (cursor) query.set('cursor', cursor);
      return call(`floorplans?${query}`);
    },
    get: id => call(floorplanPath(id)),
    processing: id => call(`${floorplanPath(id)}/processing`),
    // no-cache makes the browser send If-None-Match and reuse its copy on a 304;
    // no-store, the default for every other read, never keeps a copy.
    artifact: (id, artifact) => call(`${floorplanPath(id)}/artifacts/${encodeURIComponent(artifact)}`, { cache: 'no-cache' }),
    upload(file, name = file.name) {
      const form = new FormData();
      form.append('image', file, name);
      return call('floorplans', { method: 'POST', body: form });
    },
    attach(id, file, role, name = file.name) {
      const form = new FormData();
      form.append('role', role);
      form.append('file', file, name);
      return call(`${floorplanPath(id)}/files`, { method: 'POST', body: form });
    },
    saveEdit: (id, basedOn, furniture) => call(`${floorplanPath(id)}/edit`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ basedOn, furniture }),
    }),
    publishEdit: (id, basedOn, furniture) => call(`${floorplanPath(id)}/edit/publish`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ basedOn, furniture }),
    }),
    discardEdit: id => call(`${floorplanPath(id)}/edit`, { method: 'DELETE' }),
    remove: id => call(floorplanPath(id), { method: 'DELETE' }),
    detach: (id, sha) => call(`${floorplanPath(id)}/files/${encodeURIComponent(sha)}`, {
      method: 'DELETE',
    }),
    review: (id, action, note = '') => call(`${floorplanPath(id)}/${encodeURIComponent(action)}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ note }),
    }),
    profile: name => call(`layer-profiles/${encodeURIComponent(name)}`),
    saveProfile: (name, profile) => call(`layer-profiles/${encodeURIComponent(name)}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(profile),
    }),
  };
}
