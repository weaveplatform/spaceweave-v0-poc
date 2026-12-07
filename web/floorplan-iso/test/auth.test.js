import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

import {
  safeNext, signInUrl, normaliseCode, checkPassword, strength, checkSignIn, checkSetup, checkAccept, explainAuth,
  ssoMessage, startHref, SSO_ERRORS,
} from '../js/auth/model.js';
import { ApiError, createApi } from '../js/api.js';

test('after signing in, only a path on this site is followed', () => {
  assert.equal(safeNext('?next=%2Fadmin.html%23users'), '/admin.html#users');
  assert.equal(safeNext(''), './');
  assert.equal(safeNext('?next=%2Fadmin.html', '#roles'), '/admin.html#roles');
  assert.equal(safeNext('?next=%2Fadmin.html%23users', '#roles'), '/admin.html#users');
  assert.equal(safeNext('', '#roles'), './');
  for (const evil of ['https://evil.example/', '//evil.example/', '/\\evil.example', 'javascript:alert(1)', '/login.html?next=/']) {
    assert.equal(safeNext(`?next=${encodeURIComponent(evil)}`), './', evil);
  }
});

test('the sign-in address brings the browser back', () => {
  assert.equal(signInUrl({ pathname: '/', search: '', hash: '' }), '/login.html');
  assert.equal(signInUrl({ pathname: '/admin.html', search: '', hash: '#users' }), '/login.html?next=%2Fadmin.html%23users');
});

test('passwords and forms are checked as the server checks them', () => {
  assert.equal(normaliseCode(' abcd-efgh ijkl '), 'ABCDEFGHIJKL');
  assert.deepEqual(checkPassword('short'), ['the password needs at least 12 characters']);
  assert.deepEqual(checkPassword('x'.repeat(257)), ['the password must be at most 256 characters']);
  assert.deepEqual(checkPassword('Ada@Example.com', 'ada@example.com'), ["the password can't be your email address"]);
  assert.deepEqual(checkPassword('correct horse battery'), []);
  assert.equal(strength('short'), 0);
  assert.ok(strength('correct horse battery staple') > strength('aaaaaaaaaaaa'));
  assert.ok(strength('Correct-Horse-9-Battery!') === 4);
  assert.deepEqual(checkSignIn({ email: 'nope', password: '' }), ['enter an email address, such as alex@example.com', 'enter your password']);
  assert.deepEqual(checkSetup({ code: '--', name: '', email: 'a@b.co', password: 'correct horse battery', confirm: 'other' }),
    ['enter the setup code', 'enter your name', "the two passwords don't match"]);
  assert.deepEqual(checkAccept({ code: 'ABC', name: '', password: 'correct horse battery', confirm: 'correct horse battery' }), []);
  assert.deepEqual(checkAccept({ code: '', name: 'x'.repeat(81), password: 'correct horse battery' }),
    ['enter the code from your invitation', 'your name must be at most 80 characters']);
});

test('refusals are said plainly', () => {
  assert.match(explainAuth(new ApiError('x', 401), 'sign-in'), /don't match/);
  assert.match(explainAuth(new ApiError('x', 429), 'sign-in'), /Too many/);
  assert.match(explainAuth(new ApiError('x', 503), 'setup'), /isn't available/);
  assert.match(explainAuth(new ApiError('x', 404), 'setup'), /already set up/);
  assert.equal(explainAuth(new ApiError('x', 422, { detail: 'the setup code is not right' }), 'setup'), 'The setup code is not right.');
  assert.match(explainAuth(new ApiError('x', 401), 'accept'), /expired or was used/);
  assert.equal(explainAuth(new ApiError('Boom', 500), 'accept'), 'Boom');
  assert.equal(explainAuth(undefined, 'accept'), 'Something went wrong.');
});

test('the product client signs in, out and keeps tokens, guarding every write', async () => {
  const sent = [];
  let signedOut = 0;
  const api = createApi(async (url, init) => {
    sent.push(`${init.method ?? 'GET'} ${url} ${init.headers?.['X-Spaceweave'] ?? '-'} ${init.body ?? ''}`.trim());
    if (url.endsWith('/me')) return new Response('{}', { status: 401 });
    return new Response('{}', { status: 200 });
  }, { onSignedOut: () => { signedOut += 1; } });
  await api.setupState();
  await api.setUp({ code: 'C' });
  await api.signIn('a@b.co', 'pw');
  await api.signOut();
  await api.acceptInvitation({ code: 'C', password: 'p' });
  await assert.rejects(api.me(), (err) => err.status === 401);
  await api.myTokens();
  await api.createMyToken({ name: 'T' });
  await api.revokeMyToken('t 1');
  assert.equal(signedOut, 1);
  assert.deepEqual(sent, [
    'GET /api/v1/setup -',
    'POST /api/v1/setup 1 {"code":"C"}',
    'POST /api/v1/session 1 {"email":"a@b.co","password":"pw"}',
    'DELETE /api/v1/session 1',
    'POST /api/v1/invitations/accept 1 {"code":"C","password":"p"}',
    'GET /api/v1/me -',
    'GET /api/v1/me/tokens -',
    'POST /api/v1/me/tokens 1 {"name":"T"}',
    'DELETE /api/v1/me/tokens/t%201 1',
  ]);
});

test('the sign-in pages wear the brand and never send their address on', async () => {
  for (const page of ['login', 'setup', 'accept']) {
    const html = await readFile(new URL(`../${page}.html`, import.meta.url), 'utf8');
    for (const want of ['js/brand/boot.js', 'admin.css', '/api/v1/branding/theme.css', 'js/auth/main.js', `data-page="${page}"`, 'name="referrer" content="no-referrer"']) {
      assert.ok(html.includes(want), `${page}.html lacks ${want}`);
    }
  }
});

test('the floor plans page hides what a person cannot do', async () => {
  const { lacking, EDITING, PLAN_ACTIONS } = await import('../js/account.js');
  assert.deepEqual(lacking(null), EDITING);
  assert.deepEqual(lacking({ actions: ['floorplans:GetFloorPlan'] }), EDITING);
  assert.deepEqual(lacking({ actions: EDITING }), []);
  // On a plan, its own permissions decide its controls; uploading stays person-wide.
  assert.deepEqual(lacking({ actions: EDITING }, ['floorplans:ApproveFloorPlan']),
    PLAN_ACTIONS.filter((a) => a !== 'floorplans:ApproveFloorPlan'));
  assert.deepEqual(lacking({ actions: [] }, PLAN_ACTIONS), ['floorplans:UploadFloorPlan']);
  const html = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  const css = await readFile(new URL('../styles.css', import.meta.url), 'utf8');
  for (const id of ['import-open', 'approve', 'retrace', 'send-back', 'edit-layout', 'delete-plan']) {
    const needs = html.match(new RegExp(`id="${id}"[^>]*data-needs="([^"]+)"`))?.[1];
    assert.ok(EDITING.includes(needs), id);
  }
  // Each action a control needs has the rule that hides it.
  for (const a of EDITING) assert.ok(css.includes(`[data-cannot~="${a}"] [data-needs="${a}"]`), a);
});

test('a plan opened shows its SRN and its own permissions', async () => {
  const { planOpened, startAccount } = await import('../js/account.js');
  const el = (extra = {}) => ({ hidden: true, textContent: '', href: '', title: '', addEventListener() {}, setAttribute() {}, contains: () => false, replaceChildren(...c) { this.children = c; }, ...extra });
  const nodes = new Map();
  const doc = {
    documentElement: { dataset: {} },
    querySelector: (sel) => { if (!nodes.has(sel)) nodes.set(sel, el()); return nodes.get(sel); },
    addEventListener() {},
    createElement: () => ({}),
  };
  const api = {
    me: async () => ({ name: 'Raj', actions: ['floorplans:UpdateFloorPlan', 'floorplans:GetFloorPlan'] }),
    permissions: async (id) => {
      if (id === 'gone') throw new Error('404');
      return { srn: 'srn:spaceweave:floorplans::site/s/building/b/floor/l3/plan/p', actions: ['floorplans:GetFloorPlan'] };
    },
  };
  // Before anyone is known, nothing changes.
  await planOpened('p', doc, api);
  assert.equal(doc.documentElement.dataset.cannot, undefined);
  globalThis.location ??= { pathname: '/', search: '' };
  await startAccount(doc, api);
  assert.ok(!doc.documentElement.dataset.cannot.includes('floorplans:UpdateFloorPlan'));
  assert.equal(nodes.get('#account-admin').hidden, true);
  await planOpened('p', doc, api);
  assert.ok(doc.documentElement.dataset.cannot.includes('floorplans:UpdateFloorPlan'));
  assert.equal(nodes.get('#plan-srn').hidden, false);
  await planOpened('gone', doc, api);
  assert.ok(!doc.documentElement.dataset.cannot.includes('floorplans:UpdateFloorPlan'));
  assert.equal(nodes.get('#plan-srn').hidden, true);
});

test('a refused single sign-on is explained', () => {
  assert.equal(ssoMessage(''), '');
  assert.equal(ssoMessage('?next=%2Fadmin.html'), '');
  assert.equal(ssoMessage('?error=no-account'), SSO_ERRORS['no-account']);
  // A reason this page doesn't know still says something.
  assert.equal(ssoMessage('?error=something-new'), SSO_ERRORS.failed);
  for (const reason of ['unavailable', 'expired', 'denied', 'failed', 'no-email', 'domain', 'no-account', 'taken', 'disabled']) {
    assert.ok(SSO_ERRORS[reason], reason);
  }
});

test('a provider button comes back to where sign-in was asked for', () => {
  assert.equal(startHref('/auth/sign-in/entra', ''), '/auth/sign-in/entra');
  assert.equal(startHref('/auth/sign-in/entra', '?next=%2Fadmin.html', '#roles'), '/auth/sign-in/entra?next=%2Fadmin.html%23roles');
  assert.equal(startHref('/auth/sign-in/entra', '?next=https%3A%2F%2Fevil.test'), '/auth/sign-in/entra');
});

test('the client asks for the sign-in options', async () => {
  const urls = [];
  const api = createApi(async (url) => { urls.push(url); return new Response('{"localSignIn":true,"providers":[]}', { status: 200 }); });
  assert.deepEqual(await api.signInOptions(), { localSignIn: true, providers: [] });
  assert.match(urls[0], /\/api\/v1\/sign-in-options$/);
});
