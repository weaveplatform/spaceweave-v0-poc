import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  indexPlaces, trail, floorsOfPlans, unassigned, revisions, nextOrdinal,
  checkOrganisation, checkSite, checkBuilding, checkFloor, siteInput, explain,
  MAX_NAME, MIN_ORDINAL, MAX_ORDINAL,
} from '../js/admin/model.js';
import { createAdminClient } from '../js/admin/client.js';
import { ApiError } from '../js/api.js';

const places = {
  organisation: { id: 'default', name: 'Acme', version: 2 },
  sites: [{
    id: 'hq-1', organisationId: 'default', name: 'HQ', timezone: 'Europe/London', version: 1,
    buildings: [{
      id: 'a-1', siteId: 'hq-1', name: 'Tower A', version: 1,
      floors: [
        { id: 'b1-1', buildingId: 'a-1', name: 'Basement', ordinal: -1, plans: [], version: 1 },
        {
          id: 'l1-1', buildingId: 'a-1', name: 'Level 1', ordinal: 1, version: 4, current: 'old',
          plans: [{ id: 'new', assignedAt: '2026-12-02T00:00:00Z' }, { id: 'old', assignedAt: '2026-12-01T00:00:00Z' }, { id: 'gone', assignedAt: '2026-11-01T00:00:00Z' }],
        },
      ],
    }],
  }, { id: 'north-1', organisationId: 'default', name: 'North', timezone: 'UTC', version: 1 }],
};
const plans = [
  { id: 'old', status: 'approved', createdAt: '2026-12-01' },
  { id: 'new', status: 'approved', createdAt: '2026-12-02' },
  { id: 'loose-a', status: 'draft', createdAt: '2026-11-03' },
  { id: 'loose-b', status: 'queued', createdAt: '2026-12-03' },
];

test('the places index walks the tree both ways', () => {
  const index = indexPlaces(places);
  assert.equal(index.get('default').kind, 'organisation');
  assert.deepEqual(index.get('default').children, ['hq-1', 'north-1']);
  assert.deepEqual(index.get('a-1').children, ['b1-1', 'l1-1']);
  assert.equal(index.get('north-1').children.length, 0, 'a site with no buildings field');
  assert.deepEqual(trail(index, 'l1-1').map((n) => n.record.name), ['Acme', 'HQ', 'Tower A', 'Level 1']);
  assert.deepEqual(trail(index, 'nope'), []);
});

test('plans are on a floor, or unassigned newest first', () => {
  const index = indexPlaces(places);
  assert.equal(floorsOfPlans(index).get('old').id, 'l1-1');
  assert.deepEqual(unassigned(plans, index).map((p) => p.id), ['loose-b', 'loose-a']);
});

test("a floor's revisions say which may become current", () => {
  const floor = places.sites[0].buildings[0].floors[1];
  const revs = revisions(floor, plans);
  assert.deepEqual(revs.map((r) => [r.id, r.current, r.canBeCurrent]), [
    ['new', false, true],
    ['old', true, false], // already current
    ['gone', false, false], // deleted from the catalogue since
  ]);
  assert.equal(revs[2].entry, null);
});

test('a new floor goes on top', () => {
  assert.equal(nextOrdinal({ floors: [] }), 0);
  assert.equal(nextOrdinal({}), 0);
  assert.equal(nextOrdinal(places.sites[0].buildings[0]), 2);
  assert.equal(nextOrdinal({ floors: [{ ordinal: MAX_ORDINAL }] }), MAX_ORDINAL);
});

test('forms are checked as the server checks them', () => {
  assert.deepEqual(checkOrganisation({ name: 'Acme', region: 'eu-west' }), []);
  assert.match(checkOrganisation({ name: 'Acme', region: 'EU West' })[0], /region/);
  assert.match(checkOrganisation({ name: '' })[0], /name is required/);
  assert.deepEqual(checkSite({ name: 'HQ', timezone: 'Europe/London', address: '', latitude: null, longitude: null }), []);
  assert.match(checkSite({ name: 'HQ', timezone: '' }).join(), /timezone is required/);
  assert.match(checkSite({ name: 'HQ', timezone: 'UTC', latitude: 1, longitude: null }).join(), /together/);
  assert.match(checkSite({ name: 'HQ', timezone: 'UTC', latitude: 91, longitude: 0 }).join(), /latitude must be/);
  assert.match(checkSite({ name: 'HQ', timezone: 'UTC', latitude: 0, longitude: NaN }).join(), /longitude must be/);
  assert.match(checkSite({ name: 'HQ', timezone: 'UTC', address: 'a\nb' }).join(), /one line/);
  assert.match(checkBuilding({ name: ' A' })[0], /spaces/);
  assert.match(checkBuilding({ name: 'x'.repeat(MAX_NAME + 1) })[0], /at most 80/);
  assert.deepEqual(checkBuilding({ name: '東京タワー' }), []);
  assert.deepEqual(checkFloor({ name: 'Basement', ordinal: MIN_ORDINAL }), []);
  assert.match(checkFloor({ name: 'Roof', ordinal: 1.5 })[0], /whole number/);
  assert.match(checkFloor({ name: 'Roof', ordinal: NaN })[0], /whole number/);
});

test('a site form becomes the API input', () => {
  assert.deepEqual(siteInput({ name: ' HQ ', timezone: 'UTC', address: '  ', latitude: '', longitude: '' }), { name: 'HQ', timezone: 'UTC' });
  assert.deepEqual(siteInput({ name: 'HQ', timezone: 'UTC', address: '1 High St', latitude: '51.5', longitude: '-0.12' }),
    { name: 'HQ', timezone: 'UTC', address: '1 High St', latitude: 51.5, longitude: -0.12 });
});

test('failures say what to do', () => {
  assert.equal(explain(new ApiError('no', 401)).signedOut, true);
  const refused = explain(new ApiError('no', 403));
  assert.equal(refused.signedOut, undefined);
  assert.match(refused.message, /permission/);
  const stale = explain(new ApiError('It has changed since it was read. Reload it and make the change again.', 409));
  assert.equal(stale.reload, true);
  assert.match(stale.message, /Someone else changed this/);
  const inUse = explain(new ApiError('Tower A has 1 floor; delete them first.', 409));
  assert.equal(inUse.message, 'Tower A has 1 floor; delete them first.');
  assert.equal(explain(undefined).message, 'Something went wrong.');
});

test('the admin client sends the cookie, guards writes and sends versions', async () => {
  const sent = [];
  const fetch = async (url, init) => {
    sent.push([init.method, url, init.headers['X-Spaceweave'], init.body ?? '', init.credentials]);
    if (url.includes('fail')) return new Response(JSON.stringify({ detail: 'Tower A has 1 floor.', type: 'x' }), { status: 409 });
    if (url.includes('proxy')) return new Response('<html>', { status: 502 });
    if (init.method === 'DELETE' && !url.includes('/plans/')) return new Response(null, { status: 204 });
    return new Response(JSON.stringify({ id: 'x' }), { status: 200 });
  };
  const c = createAdminClient(fetch);
  await c.places();
  await c.updateOrganisation(2, { name: 'Acme' });
  await c.createSite({ name: 'HQ', timezone: 'UTC' });
  await c.updateSite('hq 1', 1, { name: 'HQ', timezone: 'UTC' });
  assert.equal(await c.deleteSite('hq-1', 2), null);
  await c.createBuilding('hq-1', { name: 'A' });
  await c.updateBuilding('a-1', 1, { name: 'B' });
  await c.deleteBuilding('a-1', 2);
  await c.createFloor('a-1', { name: 'L1', ordinal: 1 });
  await c.updateFloor('l1', 1, { name: 'L1', ordinal: 2 });
  await c.deleteFloor('l1', 2);
  await c.assignPlan('l1', 3, 'p/1', true);
  await c.assignPlan('l1', 4, 'p');
  await c.unassignPlan('l1', 5, 'p');
  assert.deepEqual(sent.map(([m, u, , b]) => `${m} ${u} ${b}`.trim()), [
    'GET /operator/v1/places',
    'PUT /operator/v1/organisation?basedOn=2 {"name":"Acme"}',
    'POST /operator/v1/sites {"name":"HQ","timezone":"UTC"}',
    'PUT /operator/v1/sites/hq%201?basedOn=1 {"name":"HQ","timezone":"UTC"}',
    'DELETE /operator/v1/sites/hq-1?basedOn=2',
    'POST /operator/v1/sites/hq-1/buildings {"name":"A"}',
    'PUT /operator/v1/buildings/a-1?basedOn=1 {"name":"B"}',
    'DELETE /operator/v1/buildings/a-1?basedOn=2',
    'POST /operator/v1/buildings/a-1/floors {"name":"L1","ordinal":1}',
    'PUT /operator/v1/floors/l1?basedOn=1 {"name":"L1","ordinal":2}',
    'DELETE /operator/v1/floors/l1?basedOn=2',
    'PUT /operator/v1/floors/l1/plans/p%2F1?basedOn=3&current=true',
    'PUT /operator/v1/floors/l1/plans/p?basedOn=4',
    'DELETE /operator/v1/floors/l1/plans/p?basedOn=5',
  ]);
  assert.ok(sent.every(([m, , guard, , creds]) => creds === 'same-origin' && guard === (m === 'GET' ? undefined : '1')));
  await assert.rejects(c.deleteSite('fail', 1), (err) => err instanceof ApiError && err.status === 409 && err.message === 'Tower A has 1 floor.');
  await assert.rejects(c.deleteSite('proxy', 1), (err) => err.status === 502 && err.message === 'HTTP 502');
});

test('the admin page is its own page with the shared brand and theme', async () => {
  const html = await readFile(new URL('../admin.html', import.meta.url), 'utf8');
  for (const want of ['js/brand/boot.js', 'styles.css', 'admin.css', '/api/v1/branding/theme.css', '/api/v1/branding/favicon', 'js/admin/main.js', 'id="sign-out"']) {
    assert.ok(html.includes(want), `admin.html lacks ${want}`);
  }
  // The session cookie, which scripts can't read, is the only credential:
  // nothing is kept in the page's storage.
  const main = await readFile(new URL('../js/admin/main.js', import.meta.url), 'utf8');
  assert.ok(!main.includes('sessionStorage') && !main.includes('localStorage'));
});

import {
  STATUS_GROUPS, statusGroup, placePath, summarise, searchPlaces, planFacets, filterPlans,
  checkBuildingNames, SITE_STEPS, checkSiteStep,
} from '../js/admin/model.js';

test('statuses fall into the groups an admin sees', () => {
  assert.deepEqual(STATUS_GROUPS.map((g) => g.id), ['approved', 'review', 'working', 'failed']);
  assert.equal(statusGroup('tracing'), 'working');
  assert.equal(statusGroup('draft'), 'review');
  assert.equal(statusGroup('mystery'), 'other');
});

test('the overview counts places and plans and finds what needs doing', () => {
  const index = indexPlaces(places);
  assert.equal(placePath(index, 'l1-1'), 'HQ › Tower A › Level 1');
  const s = summarise(index, [...plans, { id: 'odd', status: 'mystery' }]);
  assert.deepEqual([s.sites, s.buildings, s.floors, s.plans], [2, 1, 2, 5]);
  assert.deepEqual(s.byGroup, { approved: 2, review: 1, working: 1, failed: 0 });
  assert.deepEqual(s.floorsWithoutCurrent, [{ id: 'b1-1', name: 'Basement', path: 'HQ › Tower A' }]);
  assert.deepEqual(s.unassigned.map((p) => p.id), ['loose-b', 'loose-a', 'odd']);
});

test('the place search matches names below the organisation', () => {
  const index = indexPlaces(places);
  assert.deepEqual(searchPlaces(index, ''), []);
  assert.deepEqual(searchPlaces(index, 'acme'), [], 'the organisation is not a result');
  assert.deepEqual(searchPlaces(index, 'LEVEL'), [{ id: 'l1-1', kind: 'floor', name: 'Level 1', path: 'HQ › Tower A' }]);
  assert.deepEqual(searchPlaces(index, 'e', 2).map((r) => r.id), ['a-1', 'b1-1'], 'at most the limit, in tree order');
});

test('the plan filters count and keep plans', () => {
  const index = indexPlaces(places);
  assert.deepEqual(planFacets(plans, index), {
    groups: { approved: 2, review: 1, working: 1, failed: 0 },
    placement: { assigned: 2, unassigned: 2 },
  });
  const ids = (opts) => filterPlans(plans, index, opts).map((p) => p.id);
  assert.deepEqual(ids(), ['loose-b', 'new', 'old', 'loose-a']);
  assert.deepEqual(ids({ query: 'LOOSE' }), ['loose-b', 'loose-a']);
  assert.deepEqual(ids({ groups: new Set(['approved']) }), ['new', 'old']);
  assert.deepEqual(ids({ placement: new Set(['unassigned']), groups: new Set(['review']) }), ['loose-a']);
});

test('the site wizard checks each step on its own', () => {
  assert.deepEqual(SITE_STEPS.map((s) => s.id), ['details', 'location', 'buildings', 'summary']);
  const draft = { name: 'HQ', timezone: 'UTC', address: '', latitude: '91', longitude: '0', buildings: ['A', 'a', ''] };
  assert.deepEqual(checkSiteStep('details', draft), []);
  assert.deepEqual(checkSiteStep('location', draft), ['latitude must be between -90 and 90']);
  assert.deepEqual(checkSiteStep('buildings', draft), ['there are two buildings called a', 'building name is required']);
  assert.equal(checkSiteStep('summary', draft).length, 3);
  assert.deepEqual(checkSiteStep('details', { ...draft, name: '', timezone: '' }), ['name is required', 'timezone is required (an IANA name such as Europe/London)']);
  assert.deepEqual(checkBuildingNames([]), []);
});

import {
  can, initials, sectionsFor, homeFor, checkInvite, checkRole, checkToken, tokenInput, checkSettings,
  tokenState, roleNames, MAX_TOKEN_DAYS,
  splitList, issuerProblem, checkProvider, providerInput, providerState, ENTRA_ISSUER,
  VENDORS, entraIssuer, entraTenant, oktaIssuer, oktaParts, issuerOf, vendorScopes, directoryKeyProblem, GOOGLE_ISSUER,
} from '../js/admin/model.js';

const ADMIN = { capabilities: ['plans.view', 'places.manage', 'identity.manage', 'tokens.own'] };

test('sections follow the capabilities', () => {
  assert.equal(can(ADMIN, 'identity.manage'), true);
  assert.equal(can(null, 'identity.manage'), false);
  assert.deepEqual(sectionsFor(ADMIN), ['overview', 'places', 'plans', 'organisation', 'users', 'roles', 'access', 'api-tokens', 'sso', 'sign-in', 'audit', 'tokens']);
  assert.deepEqual(sectionsFor({ capabilities: ['identity.manage'] }), ['users', 'roles', 'access', 'api-tokens', 'sso', 'sign-in', 'audit']);
  assert.equal(homeFor(ADMIN), 'overview');
  assert.equal(homeFor({ capabilities: ['identity.manage'] }), 'users');
  assert.equal(homeFor({ capabilities: ['plans.view', 'tokens.own'] }), 'tokens');
  assert.equal(homeFor({ capabilities: ['plans.view'] }), 'none');
});

test('initials come from a name, or an email', () => {
  assert.equal(initials('Ada Lovelace'), 'AL');
  assert.equal(initials('Ada Byron Lovelace'), 'AL');
  assert.equal(initials('ada'), 'AD');
  assert.equal(initials('grace.hopper@example.com'), 'GH');
  assert.equal(initials(''), '?');
});

test('access forms check what the server checks', () => {
  assert.deepEqual(checkInvite({ name: 'Ada', email: 'ada@example.com', roles: ['viewer'] }), []);
  assert.deepEqual(checkInvite({ name: ' ', email: 'ada', roles: [] }), ['enter a name', 'enter an email address, such as alex@example.com', 'choose at least one role']);
  assert.deepEqual(checkRole({ name: 'Facilities', description: '', capabilities: ['plans.view'] }, [{ name: 'Editor' }]), []);
  assert.deepEqual(checkRole({ name: ' editor ', description: 'x'.repeat(201), capabilities: [] }, [{ name: 'Editor' }]),
    ['the description must be at most 200 characters', 'another role has that name', 'choose at least one capability']);
  assert.deepEqual(checkToken({ name: 'Laptop', days: '' }), []);
  assert.deepEqual(checkToken({ name: 'Laptop', days: String(MAX_TOKEN_DAYS + 1) }), [`a token lasts from 1 to ${MAX_TOKEN_DAYS} days, or leave it blank for no end`]);
  assert.deepEqual(checkToken({ name: 'Import', days: '30', capabilities: [] }, { application: true }), ['choose at least one capability']);
  assert.deepEqual(tokenInput({ name: ' Laptop ', days: '', capabilities: ['x'] }), { name: 'Laptop' });
  assert.deepEqual(tokenInput({ name: 'Import', days: '30', capabilities: ['plans.view'] }, { application: true }),
    { name: 'Import', expiresInDays: 30, capabilities: ['plans.view'] });
  assert.deepEqual(checkSettings({ sessionIdleMinutes: '480', sessionMaxHours: '168' }), []);
  assert.deepEqual(checkSettings({ sessionIdleMinutes: '4', sessionMaxHours: '0' }),
    ['a session lasts from 1 hour to 90 days in all', 'an idle session lasts at least 5 minutes']);
  assert.deepEqual(checkSettings({ sessionIdleMinutes: '121', sessionMaxHours: '2' }), ["an idle session can't last longer than a session in all"]);
});

test('token badges and role names', () => {
  const now = Date.parse('2026-12-01T12:00:00Z');
  assert.equal(tokenState({ expiresAt: '2026-11-30T00:00:00Z' }, now).label, 'Expired');
  assert.equal(tokenState({ lastUsedAt: '2026-11-30T00:00:00Z' }, now).label, 'Active');
  assert.equal(tokenState({}, now).label, 'Not used yet');
  assert.deepEqual(roleNames(['admin', 'gone'], [{ id: 'admin', name: 'Administrator' }]), ['Administrator', 'gone']);
});

test('the admin client reaches the access routes and reports a 401', async () => {
  const sent = [];
  let signedOut = 0;
  const fetch = async (url, init) => {
    sent.push(`${init.method} ${url}${init.body ? ` ${init.body}` : ''}`);
    if (url.includes('audit')) return new Response('{"title":"Unauthorized"}', { status: 401 });
    return init.method === 'DELETE' ? new Response(null, { status: 204 }) : new Response('{}', { status: 200 });
  };
  const c = createAdminClient(fetch, { onSignedOut: () => { signedOut += 1; } });
  await c.users({ q: 'ada', status: '', count: 50 });
  await c.inviteUser({ name: 'Ada', email: 'a@x.io' });
  await c.updateUser('u 1', 3, { status: 'disabled' });
  await c.resetPassword('u1');
  await c.roles();
  await c.createRole({ name: 'R', capabilities: [] });
  await c.updateRole('r1', 2, { name: 'R', capabilities: [] });
  assert.equal(await c.deleteRole('r1', 2), null);
  await c.applicationTokens();
  await c.createApplicationToken({ name: 'T', capabilities: ['plans.view'] });
  await c.revokeApplicationToken('t1');
  await c.accessSettings();
  await c.updateAccessSettings(4, { anonymousViewing: true, sessionIdleMinutes: 60, sessionMaxHours: 24 });
  await assert.rejects(c.audit(), (err) => err.status === 401);
  assert.equal(signedOut, 1);
  assert.deepEqual(sent, [
    'GET /operator/v1/users?q=ada&count=50',
    'POST /operator/v1/users {"name":"Ada","email":"a@x.io"}',
    'PATCH /operator/v1/users/u%201?basedOn=3 {"status":"disabled"}',
    'POST /operator/v1/users/u1/password-reset',
    'GET /operator/v1/roles',
    'POST /operator/v1/roles {"name":"R","capabilities":[]}',
    'PUT /operator/v1/roles/r1?basedOn=2 {"name":"R","capabilities":[]}',
    'DELETE /operator/v1/roles/r1?basedOn=2',
    'GET /operator/v1/application-tokens',
    'POST /operator/v1/application-tokens {"name":"T","capabilities":["plans.view"]}',
    'DELETE /operator/v1/application-tokens/t1',
    'GET /operator/v1/access-settings',
    'PUT /operator/v1/access-settings?basedOn=4 {"anonymousViewing":true,"sessionIdleMinutes":60,"sessionMaxHours":24}',
    'GET /operator/v1/audit?limit=100',
  ]);
});

test('the provider form', () => {
  assert.deepEqual(splitList(' a.com, b.org;a.com  c.net '), ['a.com', 'b.org', 'c.net']);
  assert.deepEqual(splitList(undefined), []);
  assert.equal(issuerProblem('https://login.microsoftonline.com/abc/v2.0'), '');
  assert.equal(issuerProblem('http://127.0.0.1:5556'), '');
  assert.equal(issuerProblem('http://localhost/dex'), '');
  assert.equal(issuerProblem(''), 'enter the issuer URL');
  assert.equal(issuerProblem(ENTRA_ISSUER), 'put your tenant ID in the issuer URL');
  assert.match(issuerProblem('not a url'), /must be a URL/);
  assert.match(issuerProblem('https://idp.example.com/?x=1'), /query/);
  assert.match(issuerProblem('http://idp.example.com'), /https/);

  const good = { name: 'Microsoft', issuer: 'https://login.example.com/t/v2.0', clientId: 'abc', clientSecret: 's', domains: 'example.com', groups: ['g1', ''], groupRoles: ['editor', ''] };
  assert.deepEqual(checkProvider(good, [{ name: 'Okta' }]), []);
  assert.deepEqual(checkProvider({ ...good, name: 'okta ' }, [{ name: 'Okta' }]), ['a provider is already called okta']);
  assert.deepEqual(checkProvider({ name: '', issuer: '', clientId: '' }), ['enter a name', 'enter the issuer URL', 'enter the client ID']);
  assert.deepEqual(checkProvider({ ...good, clientId: 'a b', clientSecret: 'x'.repeat(1001) }),
    ['the client ID must be one word of at most 200 characters', 'the client secret must be at most 1000 characters']);
  assert.deepEqual(checkProvider({ ...good, issuer: `https://x.io/${'a'.repeat(300)}` }), ['the issuer URL must be at most 300 characters']);
  assert.deepEqual(checkProvider({ ...good, domains: 'nodot, @ok.org' }), ['nodot is not an email domain, such as example.com']);
  assert.deepEqual(checkProvider({ ...good, groups: ['', 'g2', 'x'.repeat(201)], groupRoles: ['viewer', '', 'viewer'] }),
    ['name the group for each mapping, or remove the row', 'choose the role group g2 gives', 'a group must be at most 200 characters']);

  assert.deepEqual(providerInput({
    name: ' Microsoft ', issuer: 'https://login.example.com/t/v2.0/', clientId: ' abc ', clientSecret: '',
    enabled: 'on', linkByEmail: 'on', domains: '@Example.com, other.org', defaultRoles: ['viewer'],
    groups: [' g1 ', '', 'g3'], groupRoles: ['editor', '', ''], scopes: 'openid  email', emailClaim: ' upn ', nameClaim: '', groupsClaim: '',
  }), {
    vendor: 'oidc', name: 'Microsoft', issuer: 'https://login.example.com/t/v2.0', clientId: 'abc', enabled: true, createUsers: false, linkByEmail: true,
    domains: ['example.com', 'other.org'], defaultRoles: ['viewer'], groupRoles: [{ group: 'g1', role: 'editor' }],
    scopes: ['openid', 'email'], claims: { email: 'upn' },
  });
  // A typed secret is sent; a blank one keeps what is stored.
  assert.equal(providerInput({ ...good, clientSecret: 'new' }).clientSecret, 'new');
  assert.equal('clientSecret' in providerInput({ ...good, clientSecret: '' }), false);
  assert.deepEqual(providerState({ enabled: true }), { label: 'On', tone: 'ok' });
  assert.deepEqual(providerState({ enabled: false }), { label: 'Off', tone: 'hollow' });
});

test('the admin client reaches the provider routes', async () => {
  const sent = [];
  const fetch = async (url, init) => {
    sent.push(`${init.method} ${url}${init.body ? ` ${init.body}` : ''}`);
    return init.method === 'DELETE' ? new Response(null, { status: 204 }) : new Response('{}', { status: 200 });
  };
  const c = createAdminClient(fetch);
  await c.providers();
  await c.createProvider({ name: 'M' });
  await c.updateProvider('entra', 2, { name: 'M' });
  assert.equal(await c.deleteProvider('entra', 3), null);
  await c.checkProvider('entra');
  assert.deepEqual(sent, [
    'GET /operator/v1/identity-providers',
    'POST /operator/v1/identity-providers {"name":"M"}',
    'PUT /operator/v1/identity-providers/entra?basedOn=2 {"name":"M"}',
    'DELETE /operator/v1/identity-providers/entra?basedOn=3',
    'POST /operator/v1/identity-providers/entra/check',
  ]);
});

test('each identity provider has its own form', () => {
  assert.deepEqual(Object.keys(VENDORS), ['entra', 'google', 'okta', 'oidc']);
  // Entra: the tenant makes the issuer, and back.
  assert.equal(entraIssuer(' abc '), 'https://login.microsoftonline.com/abc/v2.0');
  assert.equal(entraTenant('https://login.microsoftonline.com/abc/v2.0'), 'abc');
  assert.equal(entraTenant('https://idp.example.com'), '');
  assert.equal(entraTenant(undefined), '');
  // Okta: the org server, or a custom one.
  assert.equal(oktaIssuer('https://Acme.okta.com/admin', ''), 'https://acme.okta.com');
  assert.equal(oktaIssuer('acme.okta.com', ' default '), 'https://acme.okta.com/oauth2/default');
  assert.deepEqual(oktaParts('https://acme.okta.com/oauth2/default'), { domain: 'acme.okta.com', server: 'default' });
  assert.deepEqual(oktaParts('nope'), { domain: '', server: '' });
  assert.deepEqual(vendorScopes('okta', 'https://acme.okta.com'), ['openid', 'profile', 'email', 'groups']);
  assert.deepEqual(vendorScopes('okta', 'https://acme.okta.com/oauth2/default'), []);
  assert.deepEqual(vendorScopes('entra', 'x'), []);
  assert.equal(issuerOf({ vendor: 'google' }), GOOGLE_ISSUER);
  assert.equal(issuerOf({ issuer: ' https://idp.example.com/ ' }), 'https://idp.example.com');

  const base = { name: 'X', clientId: 'c', groups: [], groupRoles: [] };
  assert.deepEqual(checkProvider({ ...base, vendor: 'entra', tenant: 'abc-123' }), []);
  assert.deepEqual(checkProvider({ ...base, vendor: 'entra', tenant: '' }), ['enter the Directory (tenant) ID']);
  assert.match(checkProvider({ ...base, vendor: 'entra', tenant: 'common' })[0], /not common/);
  assert.match(checkProvider({ ...base, vendor: 'entra', tenant: 'a b' })[0], /GUID/);
  assert.deepEqual(checkProvider({ ...base, vendor: 'okta', oktaDomain: 'acme.okta.com', oktaServer: 'default' }), []);
  assert.deepEqual(checkProvider({ ...base, vendor: 'okta', oktaDomain: '' }), ['enter your Okta domain']);
  assert.deepEqual(checkProvider({ ...base, vendor: 'okta', oktaDomain: 'acme', oktaServer: 'a/b' }),
    ['the Okta domain is a host name, such as example.okta.com', 'the authorization server ID is one word, such as default']);

  // Google: domains when it makes or matches accounts; a real key.
  const key = JSON.stringify({ type: 'service_account', client_email: 'sa@p.iam.gserviceaccount.com', private_key: '-----BEGIN PRIVATE KEY-----' });
  assert.deepEqual(checkProvider({ ...base, vendor: 'google', domains: 'example.com', createUsers: 'on', directoryKey: key }), []);
  assert.match(checkProvider({ ...base, vendor: 'google', domains: '', linkByEmail: 'on' })[0], /Workspace domains/);
  assert.deepEqual(checkProvider({ ...base, vendor: 'google', domains: '' }), []);
  assert.match(checkProvider({ ...base, vendor: 'google', domains: 'example.com', directoryKey: '{"type":"user"}' })[0], /service account key/);
  assert.equal(directoryKeyProblem(key), '');
  assert.match(directoryKeyProblem('not json'), /JSON file/);
  assert.match(directoryKeyProblem('x'.repeat(10001)), /at most/);

  assert.deepEqual(providerInput({ ...base, vendor: 'google', name: 'Google', domains: 'example.com', googleGroups: 'on', directoryKey: ` ${key} ` }), {
    vendor: 'google', name: 'Google', issuer: GOOGLE_ISSUER, clientId: 'c', googleGroups: true, directoryKey: key,
    enabled: false, createUsers: false, linkByEmail: false, domains: ['example.com'], defaultRoles: [], groupRoles: [],
  });
  const okta = providerInput({ ...base, vendor: 'okta', oktaDomain: 'acme.okta.com', oktaServer: '' });
  assert.equal(okta.issuer, 'https://acme.okta.com');
  assert.deepEqual(okta.scopes, ['openid', 'profile', 'email', 'groups']);
  assert.equal('googleGroups' in okta, false);
  assert.equal(providerInput({ ...base, vendor: 'ping', issuer: 'https://x.io' }).vendor, 'oidc');
});

test('role assignments: scopes, states and checks', async () => {
  const { scopeKey, placeOf, scopeOptions, scopeLabel, assignmentState, checkAssignment, sectionsFor } = await import('../js/admin/model.js');
  assert.equal(scopeKey({ kind: 'organisation', id: 'default' }), 'org');
  assert.equal(scopeKey({ kind: 'floor', id: 'l3' }), 'floor:l3');
  assert.deepEqual(placeOf('org'), { kind: 'organisation', id: 'default' });
  assert.deepEqual(placeOf('site:a:b'), { kind: 'site', id: 'a:b' });
  const opts = scopeOptions({ sites: [{ id: 's', name: 'London', buildings: [{ id: 'b', name: 'B1', floors: [{ id: 'f', name: 'L3' }] }] }] });
  assert.deepEqual(opts.map((o) => o.key), ['org', 'site:s', 'building:b', 'floor:f']);
  assert.equal(scopeLabel({ kind: 'floor', id: 'f' }, opts), 'London › B1 › L3');
  assert.match(scopeLabel({ kind: 'floor', id: 'gone' }, opts), /no longer exists/);
  const now = Date.parse('2026-06-01T00:00:00Z');
  assert.equal(assignmentState({}, now).label, 'In force');
  assert.equal(assignmentState({ validFrom: '2026-07-01T00:00:00Z' }, now).label, 'Starts later');
  assert.equal(assignmentState({ validUntil: '2026-05-01T00:00:00Z' }, now).label, 'Ended');
  assert.equal(assignmentState({ validUntil: '2026-07-01T00:00:00Z' }, now).label, 'Until a date');
  assert.deepEqual(checkAssignment({ principalType: 'user', principalId: 'u', roleId: 'viewer' }), []);
  assert.equal(checkAssignment({ principalType: 'x', principalId: '', roleId: '' }).length, 3);
  assert.match(checkAssignment({ principalType: 'group', principalId: ' ', roleId: 'r' })[0], /group/);
  assert.match(checkAssignment({ principalType: 'user', principalId: 'u', roleId: 'r', validFrom: '2030-01-02', validUntil: '2030-01-01' })[0], /after the start/);
  assert.match(checkAssignment({ principalType: 'user', principalId: 'u', roleId: 'r', validUntil: '2001-01-01' })[0], /future/);
  assert.ok(sectionsFor({ capabilities: ['identity.manage'] }).includes('access'));
});
