import test from 'node:test';
import assert from 'node:assert/strict';
import { accessGroups, accessHome, accessSection, searchAdmin } from '../js/admin/navigation.js';
import { peoplePageStart, readAccessSection, readPeople } from '../js/admin/access-data.js';
import { indexPlaces } from '../js/admin/model.js';

const allowed = (...actions) => ({ actions });
const places = indexPlaces({
  organisation: { id: 'org', name: 'Spaceweave' },
  sites: [{ id: 'a1', name: 'London' }],
});

test('Access management lists only permitted destinations and maps existing detail addresses', () => {
  const person = allowed('identity:ListGroups', 'identity:ListGuardrails', 'events:ListEvents');
  assert.deepEqual(accessGroups(person).map(([group, pages]) => [group, pages.map(([id]) => id)]), [
    ['Identity', ['groups']], ['Permissions', ['guardrails']], ['Activity', ['audit']],
  ]);
  assert.equal(accessHome(person), 'groups');
  assert.equal(accessHome(allowed()), undefined);
  assert.equal(accessSection('group/office'), 'groups');
  assert.equal(accessSection('token/robot'), 'api-tokens');
  assert.equal(accessSection('webhook/receiver'), 'webhooks');
});

test('administration search matches permitted pages and available places', () => {
  const ids = (person, query) => searchAdmin(person, places, query).map(({ id }) => id);
  const person = allowed('identity:ListPolicies', 'places:ListSites', 'events:ListSubscriptions');
  assert.deepEqual(ids(person, 'polic'), ['policies']);
  assert.deepEqual(ids(person, 'event subscriptions'), ['webhooks']);
  assert.deepEqual(ids(person, 'london'), ['a1']);
  assert.deepEqual(ids(person, 'actions reference'), []);
  assert.deepEqual(ids(allowed('identity:SimulatePrincipalPolicy'), 'actions reference'), ['actions']);
  assert.deepEqual(ids(allowed(), 'london'), []);
  assert.deepEqual(ids(allowed(), 'dashboard'), ['overview']);
  assert.deepEqual(ids(allowed(), ' '), []);
});

test('People preserves server filters and reloads the last valid page if the total shrinks', async () => {
  const calls = [];
  const users = { total: 27, users: [{ id: 'last' }] };
  const client = { users: async (request) => { calls.push(request); return request.start === 25 ? users : { total: 27, users: [] }; } };
  assert.deepEqual(await readPeople(client, { query: 'sam', status: 'active', start: 50 }), {
    start: 25, query: 'sam', status: 'active', users,
  });
  assert.deepEqual(calls, [
    { q: 'sam', status: 'active', start: 50, count: 25 },
    { q: 'sam', status: 'active', start: 25, count: 25 },
  ]);
  assert.equal(peoplePageStart(0, 25), 0);
  assert.equal(peoplePageStart(25, 25), 0);
  assert.equal(peoplePageStart(51, 50), 50);
});

test('failed supplemental requests leave the primary access page usable', async () => {
  const access = { query: '', status: '', start: 0 };
  const client = {
    users: async () => ({ total: 1, users: [{ id: 'sam' }] }),
    groups: async () => { throw new Error('Unavailable'); },
  };
  const page = await readAccessSection({ id: 'users', tab: '' }, { client, access, person: allowed('identity:ListGroups') });
  assert.equal(page.access.roles, null);
  assert.equal(page.access.users.users[0].id, 'sam');

  const record = { id: 'policy-id', name: 'Policy' };
  const detail = await readAccessSection({ id: 'policy/policy-id', tab: 'versions' }, {
    person: allowed('identity:GetPolicyVersion'),
    client: { policy: async (id) => { assert.equal(id, record.id); return record; },
      policyVersions: async () => { throw new Error('Unavailable'); },
      policyEntities: () => assert.fail('an unauthorised supplemental resource should not be requested') },
  });
  assert.deepEqual(detail.iam, { policy: record, versions: null, entities: null });
});

test('primary request errors are available to the view and keep their HTTP status', async () => {
  const refused = Object.assign(new Error('Access denied'), { status: 403 });
  await assert.rejects(readAccessSection({ id: 'sign-in', tab: '' }, {
    client: { accessSettings: async () => { throw refused; } }, person: allowed(),
  }), (error) => error === refused);
});
