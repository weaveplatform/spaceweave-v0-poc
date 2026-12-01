// The sign-in, setup and invitation pages' rules, free of the DOM so Node
// can test them. The password rule must match internal/identity/core.

export const MIN_PASSWORD = 12;
export const MAX_PASSWORD = 256;
export const MAX_NAME = 80;
const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

/**
 * Where to go after signing in: ?next= when it is a path on this site, and
 * the floor plans page otherwise. An absolute or protocol-relative URL is
 * refused, so a link can't use the sign-in page to send someone elsewhere.
 */
export function safeNext(search, hash = '') {
  const next = new URLSearchParams(search).get('next') ?? '';
  if (!next.startsWith('/') || next.startsWith('//') || next.startsWith('/\\')) return './';
  // Back to a sign-in page would loop.
  if (/^\/(login|setup|accept)\.html/.test(next)) return './';
  // The server's redirect can't name the fragment, which browsers never
  // send; the browser keeps it on the sign-in page's address instead.
  return next.includes('#') || !hash ? next : next + hash;
}

/** The sign-in page's address for coming back to where we are. */
export function signInUrl(loc) {
  const here = `${loc.pathname}${loc.search}${loc.hash}`;
  return here === '/' || here === '' ? '/login.html' : `/login.html?next=${encodeURIComponent(here)}`;
}

/** A one-time code as typed: case, spaces and dashes don't matter. */
export const normaliseCode = (code) => String(code ?? '').replace(/[\s-]/g, '').toUpperCase();

export function checkPassword(password, email = '') {
  const out = [];
  if (password.length < MIN_PASSWORD) out.push(`the password needs at least ${MIN_PASSWORD} characters`);
  else if (password.length > MAX_PASSWORD) out.push(`the password must be at most ${MAX_PASSWORD} characters`);
  else if (email && password.trim().toLowerCase() === email.trim().toLowerCase()) out.push("the password can't be your email address");
  return out;
}

/** How strong a password looks, 0 to 4, for the meter; the server's rule is checkPassword. */
export function strength(password) {
  if (password.length < MIN_PASSWORD) return 0;
  const kinds = [/[a-z]/, /[A-Z]/, /\d/, /[^A-Za-z0-9]/].filter((re) => re.test(password)).length;
  return Math.min(4, 1 + (password.length >= 16 ? 1 : 0) + (kinds >= 3 ? 1 : 0) + (password.length >= 20 && kinds >= 2 ? 1 : 0));
}

export const STRENGTH = ['Too short', 'Weak', 'Fair', 'Good', 'Strong'];

function checkName(name) {
  if (!name.trim()) return ['enter your name'];
  if (name.trim().length > MAX_NAME) return [`your name must be at most ${MAX_NAME} characters`];
  return [];
}

function checkEmail(email) {
  return EMAIL.test(email.trim()) ? [] : ['enter an email address, such as alex@example.com'];
}

function checkConfirm({ password, confirm }) {
  return confirm !== undefined && confirm !== password ? ["the two passwords don't match"] : [];
}

export function checkSignIn({ email, password }) {
  return [...checkEmail(email), ...(password ? [] : ['enter your password'])];
}

export function checkSetup(v) {
  return [
    ...(normaliseCode(v.code) ? [] : ['enter the setup code']),
    ...checkName(v.name), ...checkEmail(v.email),
    ...checkPassword(v.password, v.email), ...checkConfirm(v),
  ];
}

export function checkAccept(v) {
  return [
    ...(normaliseCode(v.code) ? [] : ['enter the code from your invitation']),
    ...(v.name?.trim() ? checkName(v.name) : []),
    ...checkPassword(v.password), ...checkConfirm(v),
  ];
}

/** What to say when the server refuses: the action names the form. */
export function explainAuth(err, action) {
  const status = err?.status;
  if (status === 429) return 'Too many attempts. Wait a few minutes, then try again.';
  if (status === 503) return "Signing in isn't available right now. Try again in a moment.";
  if (action === 'sign-in' && (status === 401 || status === 422)) return "That email and password don't match an account that can sign in.";
  if (action === 'setup' && status === 404) return 'This server is already set up. Sign in instead.';
  if (action === 'accept' && (status === 401 || status === 404)) {
    return 'That code has expired or was used already. Ask an administrator for a new one.';
  }
  // A 422's detail is the server's own list of what to fix.
  if (status === 422 && err?.problem?.detail) return sentence(err.problem.detail);
  return err?.message || 'Something went wrong.';
}

const sentence = (s) => {
  const t = s.trim();
  return t[0].toUpperCase() + t.slice(1) + (/[.!?]$/.test(t) ? '' : '.');
};

/** Why a single sign-on was refused, as the server's ?error= names it. */
export const SSO_ERRORS = {
  unavailable: "That way of signing in isn't available. Choose another, or ask an administrator.",
  expired: 'The sign-in took too long, or was already used. Try again.',
  denied: "Your organisation's sign-in didn't let you in. Try again, or ask an administrator.",
  failed: "Your organisation's answer couldn't be checked. Try again; if it keeps happening, an administrator can see why in the audit log.",
  'no-email': "Your organisation's sign-in didn't share a usable email address. Ask an administrator.",
  domain: "Your email address isn't one this server lets sign in.",
  'no-account': "There's no account for you here yet. Ask an administrator to invite you.",
  taken: 'An account already has your email address, and it signs in another way. Ask an administrator.',
  disabled: 'Your account is disabled. Ask an administrator.',
};

/** What to say for the sign-in page's ?error=, or "" for none. */
export function ssoMessage(search) {
  const code = new URLSearchParams(search).get('error');
  if (!code) return '';
  return SSO_ERRORS[code] ?? SSO_ERRORS.failed;
}

/**
 * Where a provider's button goes: its start address, with where to come
 * back to. The server checks next again; this keeps the page's own rule.
 */
export function startHref(startUrl, search, hash = '') {
  const next = safeNext(search, hash);
  return next === './' ? startUrl : `${startUrl}?next=${encodeURIComponent(next)}`;
}
