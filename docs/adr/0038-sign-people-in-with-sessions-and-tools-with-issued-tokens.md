# Sign people in with sessions and tools with issued tokens

Retire the two shared environment tokens. People sign in with a session
cookie; tools send a personal token, which acts as its owner, or an
application token, which acts as itself with the capabilities an
administrator gave it. One middleware decides who each request is from, and
one access policy, by method and path, decides who reaches each route and
file; the operator handlers then ask for their capability again. Roles are
built in (Administrator, Editor, Viewer) or made by administrators from the
capabilities.

A new server is claimed with a one-time setup code that it writes, mode
0600, to `<output>/.setup-code`, or that `SPACEWEAVE_SETUP_CODE` presets for
automated deploys. Only someone who can read the server's files can claim
it, and the code works once. When every administrator is locked out,
`spaceweave identity recover EMAIL` on the server prints a one-time reset
code.

Only a secret's SHA-256 digest is stored, so a stolen database holds no
working credential, and a token works only while its record exists, so
revoking it takes effect immediately. Passwords are Argon2id hashes; an
unknown email costs the same time as a wrong password, and ten wrong
passwords suspend sign-in for a period that doubles each time. Cookie writes
need the `X-Spaceweave` header and, when sent, an Origin of the same host,
which with SameSite=Lax answers cross-site request forgery.

Identity keeps its tables in the shared database by default, and in its own
when `database.identityUrl` is set: in production, the same PostgreSQL server
under a schema and login of its own, which the product's login has no grants
on, so a fault in the rest of the application can't read password hashes or
sessions. This is the persistence decision applied to the most sensitive
module, not a second datastore to run. Single sign-on (OIDC and SAML) and
SCIM provisioning build on these records.
