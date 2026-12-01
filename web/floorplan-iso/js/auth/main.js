// The sign-in, setup and invitation pages. The page is named by
// <body data-page>; the rules are in model.js. None of these pages passes
// onSignedOut: a 401 here means a wrong password or code, not a session
// that ended.
import { createApi } from '../api.js';
import { applyIdentity, identityView, loadBrand } from '../brand/identity.js';
import { createAdminClient } from '../admin/client.js';
import {
  safeNext, checkSignIn, checkSetup, checkAccept, explainAuth, strength, STRENGTH, ssoMessage, startHref,
} from './model.js';

const $ = (sel, root = document) => root.querySelector(sel);
const api = createApi();
const page = document.body.dataset.page;

loadBrand().then((brand) => {
  if (!brand) return;
  const view = identityView(brand);
  const block = $('.brand');
  const tagline = block.querySelector('p').textContent;
  applyIdentity(document, view, block);
  // The identity's tagline describes the product; this page says what it is for.
  block.querySelector('p').hidden = false;
  block.querySelector('p').textContent = tagline;
  document.title = `${view.name} · ${tagline}`;
});

const values = (form) => Object.fromEntries(new FormData(form));

function show(form, problems) {
  $('.adm-problems', form).replaceChildren(...problems.map((p) => {
    const li = document.createElement('li');
    li.textContent = p[0].toUpperCase() + p.slice(1);
    return li;
  }));
  return problems.length > 0;
}

/** submit wires a form: check, send, and say what went wrong. */
function submit(form, check, send, action) {
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const v = values(form);
    if (show(form, check(v))) return;
    const button = $('button[type=submit]', form);
    button.disabled = true;
    try {
      await send(v);
    } catch (err) {
      show(form, [explainAuth(err, action)]);
    } finally {
      button.disabled = false;
    }
  });
}

function meter(form) {
  const box = $('.auth-meter', form);
  if (!box) return;
  const bar = $('.auth-meter-bar > span', box);
  const hint = $('small', box);
  const first = hint.textContent;
  $('input[name=password]', form).addEventListener('input', (e) => {
    const pw = e.target.value;
    const level = strength(pw);
    box.dataset.level = String(level);
    bar.style.width = pw ? `${Math.max(8, level * 25)}%` : '0';
    hint.textContent = pw ? STRENGTH[level] : first;
  });
}

async function login() {
  const form = $('#form');
  // A new server has no one to sign in as: set it up first. Someone already
  // signed in goes straight on.
  const setup = await api.setupState().catch(() => null);
  if (setup?.needed) {
    location.replace('setup.html');
    return;
  }
  if (await api.me().then(() => true, () => false)) {
    location.replace(safeNext(location.search, location.hash));
    return;
  }
  const refused = ssoMessage(location.search);
  if (refused) {
    $('#sso-error').textContent = refused;
    $('#sso-error').hidden = false;
  }
  await offerProviders(form);
  submit(form, checkSignIn, async (v) => {
    await api.signIn(v.email.trim(), v.password);
    location.assign(safeNext(location.search, location.hash));
  }, 'sign-in');
}

// A button for each single sign-on provider. With password sign-in off,
// the password form is only for administrators, so it waits behind a link.
async function offerProviders(form) {
  const opts = await api.signInOptions().catch(() => null);
  if (!opts?.providers.length) return;
  $('.auth-sso-buttons').replaceChildren(...opts.providers.map((p) => {
    const a = document.createElement('a');
    a.className = 'adm-btn adm-btn-primary adm-btn-block';
    a.href = startHref(p.startUrl, location.search, location.hash);
    a.textContent = `Sign in with ${p.name}`;
    return a;
  }));
  $('#sso').hidden = false;
  if (opts.localSignIn) return;
  $('.auth-or').hidden = true;
  form.hidden = true;
  const link = $('#password-link');
  link.hidden = false;
  link.querySelector('a').addEventListener('click', (e) => {
    e.preventDefault();
    link.hidden = true;
    form.hidden = false;
    $('input[name=email]', form).focus();
  });
}

async function setUp() {
  const form = $('#form');
  const state = await api.setupState().catch(() => null);
  if (state && !state.needed) {
    location.replace('login.html');
    return;
  }
  if (state?.codeFile) {
    const code = document.createElement('code');
    code.textContent = state.codeFile;
    $('#code-where').replaceChildren(code);
  }
  meter(form);
  const org = $('#organisation');
  const done = () => {
    org.hidden = true;
    $('#done').hidden = false;
    $('#done a.adm-btn-primary').focus();
  };
  submit(form, checkSetup, async (v) => {
    await api.setUp({ code: v.code.trim(), name: v.name.trim(), email: v.email.trim(), password: v.password });
    form.hidden = true;
    // Naming the organisation is a step of its own: the administrator is
    // signed in by now, so a failure here never undoes the account.
    const admin = createAdminClient();
    const places = await admin.places().catch(() => null);
    if (!places) {
      done();
      return;
    }
    org.hidden = false;
    const input = $('input[name=name]', org);
    input.value = places.organisation.name;
    input.select();
    input.focus();
    submit(org, (o) => (o.name.trim() ? [] : ['enter a name, or skip this step']), async (o) => {
      await admin.updateOrganisation(places.organisation.version, {
        name: o.name.trim(), ...(places.organisation.region ? { region: places.organisation.region } : {}),
      });
      done();
    }, 'organisation');
  }, 'setup');
  $('#skip-organisation').addEventListener('click', (e) => { e.preventDefault(); done(); });
}

function accept() {
  const form = $('#form');
  // A link may carry the code in its fragment, which never reaches a server
  // or its logs; it is cleared from the address bar once read.
  const code = new URLSearchParams(location.hash.slice(1)).get('code');
  if (code) {
    $('input[name=code]', form).value = code;
    history.replaceState(null, '', location.pathname);
    $('input[name=name]', form).focus();
  }
  meter(form);
  submit(form, checkAccept, async (v) => {
    await api.acceptInvitation({ code: v.code.trim(), password: v.password, ...(v.name.trim() ? { name: v.name.trim() } : {}) });
    location.assign('./');
  }, 'accept');
}

({ login, setup: setUp, accept })[page]?.();
