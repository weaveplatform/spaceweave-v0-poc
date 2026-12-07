import test from 'node:test';
import assert from 'node:assert/strict';

import {
  parseTuple, tupleText, nodeLabel, describeStep, grantOf, how, relationsFor, groupsOf, expiryOf, checkGrant,
  groupSubject, placeObject, expiresSoon, ORGANISATION,
} from '../js/admin/access.js';
import { planCapabilities, lackingEverywhere, showPlanAccess } from '../js/account.js';
import { canSomewhere, sectionsFor } from '../js/admin/model.js';

const names = {
  organisation: 'Acme',
  places: new Map([['london', { name: 'London' }], ['l3', { name: 'L3' }]]),
  people: new Map([['usr_p', 'Priya']]),
  applications: new Map([['tok_a', 'Importer']]),
  plans: new Map([['p1', 'Level 3']]),
  relations: new Map([['administrator', 'Administrator'], ['editor', 'Editor']]),
};

test('relationships read as text and back', () => {
  const t = { object: 'site:london', relation: 'administrator', subject: 'group:facilities#member' };
  assert.deepEqual(parseTuple(tupleText(t)), t);
  assert.equal(parseTuple('administrator grants plans.edit'), null);
  assert.equal(parseTuple('a@b#c'), null);
});

test('nodes are labelled by name', () => {
  assert.equal(nodeLabel('organisation:default', names), 'Acme');
  assert.equal(nodeLabel('organisation:default', {}), 'The organisation');
  assert.equal(nodeLabel('user:usr_p', names), 'Priya');
  assert.equal(nodeLabel('user:usr_x', names), 'usr_x');
  assert.equal(nodeLabel('application:tok_a', names), 'Importer (application)');
  assert.equal(nodeLabel('anonymous:*', names), 'Anyone not signed in');
  assert.equal(nodeLabel('group:facilities#member', names), 'Members of facilities group');
  assert.equal(nodeLabel('group:facilities', names), 'facilities group');
  assert.equal(nodeLabel('plan:p1', names), 'Level 3');
  assert.equal(nodeLabel('site:london#administrator', names), 'London · Administrator');
  assert.equal(nodeLabel('floor:l3#plans.edit', names), 'L3 · plans.edit');
});

test('path steps read as sentences', () => {
  assert.equal(describeStep('site:london#administrator@group:facilities#member', names), 'Members of facilities group is Administrator on London');
  assert.equal(describeStep('group:facilities#member@user:usr_p', names), 'Priya is a member of facilities group');
  assert.equal(describeStep('floor:l3#parent@site:london', names), 'L3 is in London');
  assert.equal(describeStep('editor grants plans.edit', names), 'Editor includes plans.edit');
  assert.equal(describeStep('owners edit their own draft', names), 'owners edit their own draft');
});

test('a path is held here or inherited', () => {
  const path = ['group:f#member@user:usr_p', 'site:london#administrator@group:f#member', 'administrator grants plans.edit', 'floor:l3#parent@site:london'];
  assert.deepEqual(grantOf(path), { object: 'site:london', relation: 'administrator', subject: 'group:f#member' });
  assert.deepEqual(how(path, 'floor:l3'), { kind: 'inherited', from: 'site:london' });
  assert.deepEqual(how(path, 'site:london'), { kind: 'direct', from: null });
  assert.deepEqual(how(['plan:p#owner@user:u'].slice(1), 'plan:p'), { kind: 'other', from: null });
});

test('relations offered depend on the type', () => {
  const schema = { relations: [
    { id: 'administrator', grants: ['plans.view'], on: ['organisation', 'site'] },
    { id: 'owner', grants: ['plans.view'], on: ['plan'] },
    { id: 'parent', grants: [], on: ['site'] },
    { id: 'member', grants: [], on: ['group'] },
    { id: 'plans.view', grants: ['plans.view'], on: ['organisation'] },
  ] };
  assert.deepEqual(relationsFor(schema, 'site').map((r) => r.id), ['administrator']);
  assert.deepEqual(relationsFor(schema, 'organisation').map((r) => r.id), ['administrator']);
  assert.deepEqual(relationsFor(schema, 'group').map((r) => r.id), ['member']);
  assert.deepEqual(relationsFor(null, 'site'), []);
});

test('groups are found from membership and from what they hold', () => {
  const g = groupsOf([
    { object: 'group:b', relation: 'member', subject: 'user:1' },
    { object: 'site:x', relation: 'viewer', subject: 'group:a#member' },
    { object: 'group:b', relation: 'member', subject: 'user:2' },
  ]);
  assert.deepEqual([...g.keys()], ['a', 'b']);
  assert.equal(g.get('b').length, 2);
  assert.equal(groupsOf(null).size, 0);
});

test('expiry must be in the future', () => {
  const now = new Date('2026-01-01T00:00:00Z');
  assert.deepEqual(expiryOf('', now), { iso: undefined, problems: [] });
  assert.deepEqual(expiryOf('nonsense', now).problems, ['enter a valid end date']);
  assert.deepEqual(expiryOf('2025-01-01T00:00', now).problems, ['the end date must be in the future']);
  assert.equal(expiryOf('2027-01-01T00:00:00Z', now).iso, '2027-01-01T00:00:00.000Z');
  assert.equal(expiresSoon({ validUntil: '2026-01-01T02:00:00Z' }, now.getTime()), true);
  assert.equal(expiresSoon({ validUntil: '2026-03-01T00:00:00Z' }, now.getTime()), false);
  assert.equal(expiresSoon({}, now.getTime()), false);
});

test('a grant needs who, what and where', () => {
  assert.deepEqual(checkGrant({}), ['choose where', 'choose a relation', 'choose who']);
  assert.deepEqual(checkGrant({ object: 'site:x', relation: 'viewer', subject: groupSubject('Bad Name') }),
    ['a group name is lower-case letters, digits and dashes, at most 40']);
  assert.deepEqual(checkGrant({ object: 'site:x', relation: 'viewer', subject: groupSubject('ok') }), []);
  assert.equal(placeObject('organisation', 'default'), ORGANISATION);
  assert.equal(placeObject('floor', 'l3'), 'floor:l3');
});

test('a plan shows what may be done to it', () => {
  const me = { name: 'Priya', capabilities: ['plans.view'], somewhere: ['plans.view', 'plans.edit'] };
  const access = { objects: { 'plan:p1': ['plans.view', 'plans.edit'] }, owners: { 'plan:p1': 'Priya' } };
  assert.deepEqual(planCapabilities(access, me, 'p1'), ['plans.view', 'plans.edit']);
  assert.deepEqual(planCapabilities(access, me, 'example'), ['plans.view']);
  assert.deepEqual(planCapabilities(null, null, 'x'), []);
  assert.deepEqual(lackingEverywhere(me), ['plans.review']);
  assert.deepEqual(lackingEverywhere(null), ['plans.edit', 'plans.review']);
  showPlanAccess('p1', fakeDoc()); // nobody signed in on this page: nothing changes
});

test('someone who manages one site sees the place pages, not the organisation', () => {
  const me = { capabilities: [], somewhere: ['places.manage'] };
  assert.equal(canSomewhere(me, 'places.manage'), true);
  assert.equal(canSomewhere(null, 'places.manage'), false);
  assert.deepEqual(sectionsFor(me), ['overview', 'places', 'plans']);
});

function fakeDoc() {
  return { documentElement: { dataset: {} }, querySelector: () => null };
}
