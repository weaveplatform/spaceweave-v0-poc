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
  assert.deepEqual(ids({ query: 'Tower A', site: 'hq-1' }), ['new', 'old']);
  assert.deepEqual(ids({ query: 'Tower A', site: 'north-1' }), []);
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
  can, may, initials, sectionsFor, homeFor, detailOf, detailHref, parseRoute, routeHash, candidates, memberCountText, activeMembers, advisorRows, policyStarter, checkPolicyName, jsonProblem, prettyPolicy, blocking,
  reasonText, viaText, filterPolicies, filterActions, servicesOf, lines, checkSimulation, simulationInput, checkInvite, checkRole, checkToken, tokenInput, checkSettings,
  tokenState, roleNames, MAX_TOKEN_DAYS,
  splitList, issuerProblem, checkProvider, providerInput, providerState, ENTRA_ISSUER,
  VENDORS, entraIssuer, entraTenant, oktaIssuer, oktaParts, issuerOf, vendorScopes, directoryKeyProblem, GOOGLE_ISSUER,
} from '../js/admin/model.js';

const ADMIN = { actions: ['places:ListSites', 'places:UpdateOrganisation', 'identity:ListUsers', 'identity:ListGroups',
  'identity:ListApplicationTokens', 'identity:ListPolicies', 'identity:ListGuardrails', 'identity:SimulatePrincipalPolicy',
  'identity:ListIdentityProviders', 'identity:GetAccessSettings', 'events:ListEvents', 'events:ListSubscriptions', 'identity:ListPersonalTokens'] };

test('sections follow the actions some policy allows', () => {
  assert.equal(may(ADMIN, 'identity:ListUsers'), true);
  assert.equal(may(null, 'identity:ListUsers'), false);
  assert.equal(can({ capabilities: ['plans.view'] }, 'plans.view'), true);
  assert.deepEqual(sectionsFor(ADMIN), ['overview', 'places', 'plans', 'organisation', 'users', 'groups', 'api-tokens', 'policies',
    'guardrails', 'simulator', 'sso', 'sign-in', 'audit', 'webhooks', 'tokens', 'actions']);
  assert.deepEqual(sectionsFor({ actions: ['identity:ListPolicies'] }), ['overview', 'policies', 'actions']);
  assert.deepEqual(sectionsFor({ actions: ['events:ListEvents'] }), ['overview', 'audit', 'actions']);
  assert.deepEqual(sectionsFor({ actions: ['floorplans:ListFloorPlans'] }), ['overview', 'plans', 'actions']);
  assert.equal(homeFor({ actions: ['events:ListSubscriptions'] }), 'overview');
  assert.deepEqual(sectionsFor(null), []);
  assert.equal(homeFor(ADMIN), 'overview');
  assert.equal(homeFor({ actions: ['identity:ListUsers'] }), 'overview');
  assert.equal(homeFor({ actions: ['floorplans:GetFloorPlan', 'identity:ListPersonalTokens'] }), 'overview');
  assert.equal(homeFor({ actions: ['floorplans:GetFloorPlan'] }), 'overview');
});

test('detail pages are addressed by kind and id', () => {
  assert.deepEqual(detailOf('user/usr_1'), { kind: 'user', id: 'usr_1' });
  assert.deepEqual(detailOf('policy/A.b'), { kind: 'policy', id: 'A.b' });
  assert.deepEqual(detailOf('webhook/sub_1'), { kind: 'webhook', id: 'sub_1' });
  assert.equal(detailOf('users'), null);
  assert.equal(detailOf('group/'), null);
  assert.equal(detailOf('site/x'), null);
  assert.equal(detailOf(undefined), null);
  assert.equal(detailHref('group', 'london facilities'), '#group/london%20facilities');
  assert.equal(detailHref('user', 'usr_1', 'advisor'), '#user/usr_1/advisor');
});

test('addresses split into a page and its tab', () => {
  assert.deepEqual(parseRoute('#group/editor/members'), { id: 'group/editor', tab: 'members' });
  assert.deepEqual(parseRoute('#group/london%20facilities'), { id: 'group/london facilities', tab: '' });
  assert.deepEqual(parseRoute('#users/x'), { id: 'users', tab: 'x' });
  assert.deepEqual(parseRoute('#group'), { id: 'group', tab: '' });
  assert.deepEqual(parseRoute(''), { id: '', tab: '' });
  assert.deepEqual(parseRoute('#user/%E0%A4%A'), { id: 'user/%E0%A4%A', tab: '' });
  assert.equal(routeHash('group/editor', 'advisor'), '#group/editor/advisor');
  assert.equal(routeHash('users'), '#users');
  assert.equal(routeHash('site-1', 'plans'), '#site-1/plans');
  for (const hash of ['#user/usr_1/groups', '#policies', '#group/a%20b']) {
    const { id, tab } = parseRoute(hash);
    assert.equal(routeHash(id, tab), hash);
  }
});

test('group members: who can be added, and the words for them', () => {
  const users = [
    { id: 'u1', name: 'Sam Patel', email: 'sam@acme.example', status: 'active' },
    { id: 'u2', name: 'Priya Shah', email: 'priya@acme.example', status: 'active' },
    { id: 'u3', name: 'Raj', email: 'raj@acme.example', status: 'invited' },
    { id: 'u4', name: 'Mia', email: 'mia@acme.example', status: 'active' },
  ];
  const members = [{ id: 'u1', status: 'active' }, { id: 'u5', status: 'disabled' }];
  assert.deepEqual(candidates(users, members).map((u) => u.id), ['u2', 'u4']);
  assert.deepEqual(candidates(users, members, ' PRIYA ').map((u) => u.id), ['u2']);
  assert.deepEqual(candidates(users, members, 'mia@').map((u) => u.id), ['u4']);
  assert.deepEqual(candidates(users, [], 'nobody'), []);
  assert.equal(memberCountText(0), '0 members');
  assert.equal(memberCountText(1), '1 member');
  assert.equal(memberCountText(3), '3 members');
  assert.equal(memberCountText(undefined), '0 members');
  assert.equal(activeMembers(members), 1);
});

test('the access advisor groups actions by service, newest first', () => {
  const rows = advisorRows([
    { service: 'floorplans', action: 'floorplans:GetFloorPlan', at: '2026-12-01T10:00:00Z' },
    { service: 'identity', action: 'identity:ListUsers', at: '2026-12-02T10:00:00Z' },
    { service: 'floorplans', action: 'floorplans:ListFloorPlans', at: '2026-12-03T10:00:00Z' },
  ], ['places']);
  assert.deepEqual(rows.map((r) => [r.service, r.last, r.actions.length]), [
    ['floorplans', '2026-12-03T10:00:00Z', 2], ['identity', '2026-12-02T10:00:00Z', 1], ['places', null, 0]]);
  assert.deepEqual(advisorRows([]), []);
});

test('policy documents are checked as the server checks them', () => {
  const starter = JSON.parse(policyStarter());
  assert.equal(starter.Version, '2026-12-01');
  assert.equal(starter.Statement[0].Effect, 'Allow');
  assert.equal(JSON.parse(policyStarter('guardrail')).Statement[1].Effect, 'Deny');
  assert.deepEqual(checkPolicyName('London.Facilities'), []);
  assert.deepEqual(checkPolicyName(''), ['enter a name']);
  assert.match(checkPolicyName('bad name')[0], /letters, digits/);
  assert.deepEqual(checkPolicyName('Capabilities'), []);
  assert.equal(jsonProblem('{}'), '');
  assert.match(jsonProblem('{'), /isn't valid JSON/);
  assert.equal(prettyPolicy('{"a":1}'), '{\n  "a": 1\n}');
  assert.equal(prettyPolicy('{'), '{');
  assert.equal(blocking([{ severity: 'SECURITY_WARNING' }]), false);
  assert.equal(blocking([{ severity: 'ERROR' }]), true);
  assert.equal(blocking(undefined), false);
});

test('decisions and holdings read as IAM says them', () => {
  assert.equal(reasonText({ policy: 'DenyPlanDeletion', version: 'v1', sid: 'OnlyAdministratorsDelete', kind: 'guardrail' }),
    'DenyPlanDeletion v1 · OnlyAdministratorsDelete (guardrail)');
  assert.equal(reasonText({ policy: 'ReadOnlyAccess', sid: 'NotAllowed', kind: 'boundary', ceiling: true }),
    'ReadOnlyAccess · NotAllowed (boundary) (not allowed by it)');
  assert.equal(reasonText({ policy: 'Mine', sid: 'S', kind: 'identity' }), 'Mine · S');
  const groups = new Map([['g1', 'London facilities']]);
  assert.equal(viaText('direct'), 'Directly');
  assert.equal(viaText(undefined), 'Directly');
  assert.equal(viaText('inline'), 'Inline');
  assert.equal(viaText('setting'), 'Sign-in setting');
  assert.equal(viaText('group:g1', groups), 'Group London facilities');
  assert.equal(viaText('group:g2:inline', groups), 'Group g2 (inline)');
});

test('policies and actions filter as the console does', () => {
  const ps = [{ name: 'ReadOnlyAccess', description: 'Reads', type: 'spaceweave-managed', kind: 'identity' },
    { name: 'DenyPlanDeletion', description: 'Only admins', type: 'customer-managed', kind: 'guardrail' }];
  assert.equal(filterPolicies(ps).length, 2);
  assert.deepEqual(filterPolicies(ps, { type: 'customer-managed' }).map((p) => p.name), ['DenyPlanDeletion']);
  assert.deepEqual(filterPolicies(ps, { kind: 'identity', query: 'read' }).map((p) => p.name), ['ReadOnlyAccess']);
  assert.deepEqual(filterPolicies(ps, { query: 'ADMINS' }).map((p) => p.name), ['DenyPlanDeletion']);
  assert.deepEqual(filterPolicies(null), []);
  const as = [{ action: 'floorplans:GetFloorPlan', accessLevel: 'Read', description: 'Open a plan' },
    { action: 'places:CreateSite', accessLevel: 'Write', description: 'Create a site' }];
  assert.deepEqual(servicesOf(as), ['floorplans', 'places']);
  assert.deepEqual(filterActions(as, { service: 'places' }).map((a) => a.action), ['places:CreateSite']);
  assert.deepEqual(filterActions(as, { level: 'Read', query: 'open' }).map((a) => a.action), ['floorplans:GetFloorPlan']);
  assert.deepEqual(filterActions(undefined), []);
  assert.deepEqual(servicesOf(undefined), []);
});

test('a simulation is read from its form', () => {
  assert.deepEqual(lines('a\n b ,c\n\n'), ['a', 'b', 'c']);
  assert.deepEqual(lines(undefined), []);
  assert.deepEqual(checkSimulation({ principal: '', actions: [] }).length, 2);
  assert.deepEqual(checkSimulation({ principal: 'user:u', actions: ['*'] }), []);
  assert.deepEqual(simulationInput({ principal: 'user:usr_1', actions: 'floorplans:*', resources: '', currentTime: '', authMethod: '' }),
    { principal: { type: 'user', id: 'usr_1' }, actions: ['floorplans:*'] });
  const full = simulationInput({ principal: 'token:t', actions: 'a\nb', resources: 'srn:spaceweave:places::site/x', currentTime: '2026-12-01T10:00', authMethod: 'token' });
  assert.deepEqual(full.resources, ['srn:spaceweave:places::site/x']);
  assert.equal(full.authMethod, 'token');
  assert.equal(full.currentTime, new Date('2026-12-01T10:00').toISOString());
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
  assert.deepEqual(checkRole({ name: 'Facilities', description: '' }, [{ name: 'Editor' }]), []);
  assert.deepEqual(checkRole({ name: ' editor ', description: 'x'.repeat(201) }, [{ name: 'Editor' }]),
    ['the description must be at most 200 characters', 'another group has that name']);
  assert.deepEqual(checkToken({ name: 'Laptop', days: '' }), []);
  assert.deepEqual(checkToken({ name: 'Laptop', days: String(MAX_TOKEN_DAYS + 1) }), [`a token lasts from 1 to ${MAX_TOKEN_DAYS} days, or leave it blank for no end`]);
  assert.deepEqual(checkToken({ name: 'Import', days: '30' }), []);
  assert.deepEqual(tokenInput({ name: ' Laptop ', days: '' }), { name: 'Laptop' });
  assert.deepEqual(tokenInput({ name: 'Import', days: '30' }), { name: 'Import', expiresInDays: 30 });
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
    if (url.includes('/events?')) return new Response('{"title":"Unauthorized"}', { status: 401 });
    return init.method === 'DELETE' ? new Response(null, { status: 204 }) : new Response('{}', { status: 200 });
  };
  const c = createAdminClient(fetch, { onSignedOut: () => { signedOut += 1; } });
  await c.users({ q: 'ada', status: '', count: 50 });
  await c.inviteUser({ name: 'Ada', email: 'a@x.io' });
  await c.updateUser('u 1', 3, { status: 'disabled' });
  await c.resetPassword('u1');
  await c.groups();
  await c.user('u1');
  await c.createGroup({ name: 'R' });
  await c.updateGroup('r1', 2, { name: 'R', description: 'D' });
  assert.equal(await c.deleteGroup('r1', 2), null);
  await c.groupMembers('g 1');
  await c.addGroupMembers('g1', ['u1', 'u2']);
  assert.equal(await c.removeGroupMember('g1', 'u1'), null);
  await c.applicationTokens();
  await c.createApplicationToken({ name: 'T' });
  await c.revokeApplicationToken('t1');
  await c.accessSettings();
  await c.updateAccessSettings(4, { anonymousViewing: true, sessionIdleMinutes: 60, sessionMaxHours: 24 });
  await assert.rejects(c.events({ limit: 100 }), (err) => err.status === 401);
  assert.equal(signedOut, 1);
  assert.deepEqual(sent, [
    'GET /operator/v1/users?q=ada&count=50',
    'POST /operator/v1/users {"name":"Ada","email":"a@x.io"}',
    'PATCH /operator/v1/users/u%201?basedOn=3 {"status":"disabled"}',
    'POST /operator/v1/users/u1/password-reset',
    'GET /operator/v1/groups',
    'GET /operator/v1/users/u1',
    'POST /operator/v1/groups {"name":"R"}',
    'PUT /operator/v1/groups/r1?basedOn=2 {"name":"R","description":"D"}',
    'DELETE /operator/v1/groups/r1?basedOn=2',
    'GET /operator/v1/groups/g%201/members',
    'POST /operator/v1/groups/g1/members {"userIds":["u1","u2"]}',
    'DELETE /operator/v1/groups/g1/members/u1',
    'GET /operator/v1/application-tokens',
    'POST /operator/v1/application-tokens {"name":"T"}',
    'DELETE /operator/v1/application-tokens/t1',
    'GET /operator/v1/access-settings',
    'PUT /operator/v1/access-settings?basedOn=4 {"anonymousViewing":true,"sessionIdleMinutes":60,"sessionMaxHours":24}',
    'GET /operator/v1/events?limit=100',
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

import {
  EVENT_AREAS, eventTypeLabel, eventTypesByArea, patternLabel, normalisePatterns, authMethodText, fieldLabel, valueText, changes,
  TIME_RANGES, eventFilterProblem, eventQuery, actorChoices, subscriptionState, deliveryState, lastAttempt, answerText,
  subscriptionUrlProblem, checkSubscription, subscriptionInput, EVENTS_PAGE, MAX_SUBSCRIPTION_TYPES,
} from '../js/admin/model.js';

const CATALOGUE = [
  { type: 'spaceweave.places.site.created.v1', area: 'places', version: 1, description: 'A site was created.' },
  { type: 'spaceweave.identity.user.invited.v1', area: 'identity', version: 1, description: 'Someone was invited.' },
  { type: 'spaceweave.identity.group.member_removed.v1', area: 'identity', version: 1, description: 'Someone left a group.' },
  { type: 'spaceweave.events.subscription.created.v1', area: 'events', version: 1, description: 'A subscription was added.' },
  { type: 'spaceweave.weather.rain.started.v2', area: 'weather', version: 2, description: 'An area the page does not know.' },
];

test('event types read as words and group by area', () => {
  assert.equal(eventTypeLabel('spaceweave.identity.group.member_removed.v1'), 'Group member removed');
  assert.equal(eventTypeLabel('spaceweave.floorplans.plan.approved'), 'Plan approved');
  assert.equal(eventTypeLabel('something.else'), 'something.else');
  const groups = eventTypesByArea(CATALOGUE);
  assert.deepEqual(groups.map((g) => g.area), ['identity', 'places', 'events', 'weather']);
  assert.deepEqual(groups.map((g) => g.label), [EVENT_AREAS.identity, 'Places', 'Event subscriptions', 'Weather']);
  assert.deepEqual(groups[0].types.map((t) => t.type), ['spaceweave.identity.group.member_removed.v1', 'spaceweave.identity.user.invited.v1']);
  assert.equal(groups[0].pattern, 'spaceweave.identity.*');
  assert.equal(groups[0].prefix, 'spaceweave.identity.');
  assert.deepEqual(eventTypesByArea(undefined), []);
});

test('subscription patterns read as words and drop what a wider one covers', () => {
  assert.equal(patternLabel('*'), 'Every event');
  assert.equal(patternLabel('spaceweave.floorplans.*'), 'Everything in Floor plans');
  assert.equal(patternLabel('spaceweave.places.site.created.v1'), 'Site created');
  assert.deepEqual(normalisePatterns(['spaceweave.identity.user.invited.v1', '*']), ['*']);
  assert.deepEqual(normalisePatterns([' spaceweave.identity.* ', 'spaceweave.identity.user.invited.v1', 'spaceweave.places.site.created.v1', 'spaceweave.identity.*', '']),
    ['spaceweave.identity.*', 'spaceweave.places.site.created.v1']);
  assert.deepEqual(normalisePatterns(undefined), []);
});

test("an event's changes, sign-in method and values read as words", () => {
  assert.deepEqual(changes({ name: 'Tower B', floors: 3, previous: { name: 'Tower A', address: '1 High St' } }), [
    { key: 'name', label: 'Name', before: 'Tower A', after: 'Tower B' },
    { key: 'address', label: 'Address', before: '1 High St', after: undefined },
  ]);
  assert.deepEqual(changes({ name: 'x' }), []);
  assert.deepEqual(changes({ previous: ['x'] }), []);
  assert.deepEqual(changes(undefined), []);
  assert.equal(fieldLabel('sessionIdleMinutes'), 'Session idle minutes');
  assert.equal(fieldLabel('default_roles'), 'Default roles');
  assert.equal(valueText(undefined), '—');
  assert.equal(valueText(''), '—');
  assert.equal(valueText(true), 'Yes');
  assert.equal(valueText(['a', 'b']), 'a, b');
  assert.equal(valueText([]), '—');
  assert.equal(valueText({ a: 1 }), '{"a":1}');
  assert.equal(valueText(5), '5');
  assert.equal(authMethodText('personal-token'), 'Personal token');
  assert.equal(authMethodText('sso'), 'Single sign-on');
  assert.equal(authMethodText('magic-link'), 'Magic link');
  assert.equal(authMethodText(undefined), 'Not recorded');
});

test("the audit log's filters become the events query", () => {
  const now = Date.parse('2026-12-07T12:00:00Z');
  assert.deepEqual(eventQuery({}, { now }), { limit: EVENTS_PAGE });
  assert.deepEqual(eventQuery({ type: 'spaceweave.identity.', actor: ' user/u1 ', subject: 'srn:spaceweave:places::site/hq', range: 'hour' }, { now, cursor: 'c2' }), {
    limit: EVENTS_PAGE, type: 'spaceweave.identity.', actor: 'user/u1', subject: 'srn:spaceweave:places::site/hq', since: '2026-12-07T11:00:00.000Z', cursor: 'c2',
  });
  assert.equal(eventQuery({ range: 'week' }, { now }).since, '2026-11-30T12:00:00.000Z');
  assert.equal(eventQuery({ range: 'day' }, { now }).since, '2026-12-06T12:00:00.000Z');
  const custom = eventQuery({ range: 'custom', since: '2026-12-01T09:00Z', until: 'not a date' }, { now, limit: 10 });
  assert.deepEqual(custom, { limit: 10, since: '2026-12-01T09:00:00.000Z' });
  assert.deepEqual(TIME_RANGES.map((r) => r.id), ['hour', 'day', 'week', 'all', 'custom']);
  assert.equal(eventFilterProblem({ range: 'week', since: 'x' }), '');
  assert.equal(eventFilterProblem({ range: 'custom', since: '', until: '' }), '');
  assert.match(eventFilterProblem({ range: 'custom', since: 'x' }), /start/);
  assert.match(eventFilterProblem({ range: 'custom', until: 'x' }), /end/);
  assert.match(eventFilterProblem({ range: 'custom', since: '2026-12-02T00:00Z', until: '2026-12-01T00:00Z' }), /after its start/);
  assert.deepEqual(actorChoices({ users: [{ id: 'u1', name: 'Ada', email: 'ada@x.io' }, { id: 'u2', name: 'Bo' }], tokens: [{ id: 't1', name: 'Import' }] }), [
    { ref: 'user/u1', label: 'Ada (ada@x.io)', group: 'People' },
    { ref: 'user/u2', label: 'Bo', group: 'People' },
    { ref: 'token/t1', label: 'Import', group: 'Application tokens' },
    { ref: 'system', label: 'Spaceweave itself', group: 'Other' },
  ]);
  assert.equal(actorChoices().length, 1);
});

test('subscriptions and deliveries say how they are doing', () => {
  assert.deepEqual(subscriptionState({ enabled: true }), { label: 'On', tone: 'ok' });
  assert.deepEqual(subscriptionState({ enabled: true, failingSince: '2026-12-01T00:00:00Z' }), { label: 'Failing', tone: 'warn' });
  assert.deepEqual(subscriptionState({ enabled: false }), { label: 'Off', tone: 'hollow' });
  assert.deepEqual(subscriptionState({ enabled: false, disabledReason: 'failing' }), { label: 'Turned off: failing', tone: 'bad' });
  assert.deepEqual(deliveryState('succeeded'), { label: 'Delivered', tone: 'ok' });
  assert.deepEqual(deliveryState('failed'), { label: 'Failed', tone: 'bad' });
  assert.deepEqual(deliveryState('paused'), { label: 'Paused', tone: '' });
  const d = { attemptLog: [{ at: 'a', status: 500, latencyMs: 30 }, { at: 'b', latencyMs: 10000, error: 'timed out' }] };
  assert.equal(lastAttempt(d).at, 'b');
  assert.equal(lastAttempt({ attemptLog: [] }), null);
  assert.equal(answerText(d.attemptLog[0]), '500');
  assert.equal(answerText(d.attemptLog[1]), 'No answer');
  assert.equal(answerText({ latencyMs: 1 }), '—');
  assert.equal(answerText(null), '—');
});

test('subscription forms check what the server checks', () => {
  assert.equal(subscriptionUrlProblem('https://example.com/hook'), '');
  assert.equal(subscriptionUrlProblem('http://localhost:9000/hook'), '');
  assert.equal(subscriptionUrlProblem('http://127.0.0.1/hook'), '');
  assert.match(subscriptionUrlProblem(''), /enter/);
  assert.match(subscriptionUrlProblem('http://example.com/hook'), /https/);
  assert.match(subscriptionUrlProblem('example.com'), /full address/);
  assert.match(subscriptionUrlProblem('https://a:b@example.com/'), /user name/);
  assert.match(subscriptionUrlProblem(`https://example.com/${'x'.repeat(2000)}`), /at most/);
  assert.deepEqual(checkSubscription({ url: 'https://example.com', description: '', eventTypes: ['*'] }), []);
  assert.deepEqual(checkSubscription({ url: '', description: 'x'.repeat(201), eventTypes: [] }), [
    'enter the URL to send events to', 'the description must be at most 200 characters', 'choose at least one kind of event to send']);
  const many = Array.from({ length: MAX_SUBSCRIPTION_TYPES + 1 }, (_, i) => `spaceweave.places.t${i}.v1`);
  assert.match(checkSubscription({ url: 'https://example.com', eventTypes: many })[0], /at most 100/);
  assert.deepEqual(subscriptionInput({ url: ' https://example.com/h ', description: ' Tickets ', enabled: 'on' }, ['spaceweave.places.*', 'spaceweave.places.site.created.v1']), {
    url: 'https://example.com/h', description: 'Tickets', eventTypes: ['spaceweave.places.*'], enabled: true,
  });
  assert.equal(subscriptionInput({ url: 'https://e.io' }, ['*']).enabled, false);
  assert.equal(subscriptionInput({ url: 'https://e.io', enabled: true }, ['*']).description, '');
});

test('the admin client reaches the event routes', async () => {
  const sent = [];
  const fetch = async (url, init) => {
    sent.push(`${init.method} ${url}${init.body ? ` ${init.body}` : ''}${init.headers['X-Spaceweave'] ? ' +guard' : ''}`);
    return init.method === 'DELETE' ? new Response(null, { status: 204 }) : new Response('{}', { status: 200 });
  };
  const c = createAdminClient(fetch);
  await c.events({ type: 'spaceweave.identity.', actor: 'user/u1', subject: '', since: '2026-12-01T00:00:00Z', cursor: 'abc', limit: 50 });
  await c.events();
  await c.eventTypes();
  await c.eventSubscriptions();
  await c.eventSubscription('s 1');
  await c.createEventSubscription({ url: 'https://e.io', eventTypes: ['*'] });
  await c.updateEventSubscription('s1', 3, { url: 'https://e.io', eventTypes: ['*'], enabled: false });
  assert.equal(await c.deleteEventSubscription('s1'), null);
  await c.rotateEventSubscriptionSecret('s1');
  await c.testEventSubscription('s1');
  await c.eventDeliveries('s1');
  await c.redeliverEvent('s1', 'd 1');
  assert.deepEqual(sent, [
    'GET /operator/v1/events?type=spaceweave.identity.&actor=user%2Fu1&since=2026-12-01T00%3A00%3A00Z&cursor=abc&limit=50',
    'GET /operator/v1/events',
    'GET /operator/v1/event-types',
    'GET /operator/v1/event-subscriptions',
    'GET /operator/v1/event-subscriptions/s%201',
    'POST /operator/v1/event-subscriptions {"url":"https://e.io","eventTypes":["*"]} +guard',
    'PUT /operator/v1/event-subscriptions/s1?basedOn=3 {"url":"https://e.io","eventTypes":["*"],"enabled":false} +guard',
    'DELETE /operator/v1/event-subscriptions/s1 +guard',
    'POST /operator/v1/event-subscriptions/s1/secret +guard',
    'POST /operator/v1/event-subscriptions/s1/test +guard',
    'GET /operator/v1/event-subscriptions/s1/deliveries',
    'POST /operator/v1/event-subscriptions/s1/deliveries/d%201/redeliver +guard',
  ]);
});
