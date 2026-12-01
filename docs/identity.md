# Sign-in, roles and tokens

## The first administrator

A server nobody has set up writes a one-time setup code to
`<output>/.setup-code` (mode 0600) and logs where it is, never the code.
Open the site, enter the code with your name, email and password, and you are
signed in as its administrator; the code then stops working and the file is
removed. For an automated deploy, preset the code with `SPACEWEAVE_SETUP_CODE`
(at least 16 characters); then nothing is written.

With Docker Compose:

```sh
docker compose exec spaceweave cat web/floorplan-iso/generated/.setup-code
```

## People, roles and capabilities

Each person has roles, and each role grants capabilities:

| Capability | Allows |
|---|---|
| `plans.view` | seeing approved floor plans and the places they are on |
| `plans.edit` | uploading, laying out, retracing and deleting plans |
| `plans.review` | approving plans or sending them back |
| `places.manage` | the organisation, its sites, buildings and floors |
| `branding.manage` | the brand |
| `identity.manage` | people, roles, single sign-on, sign-in settings and application tokens |
| `system.view` | runtime diagnostics |
| `tokens.own` | personal tokens for tools |

Administrator has every capability, Editor has view, edit, review and personal
tokens, and Viewer has view. Administrators can add roles of their own.
Someone without a capability is answered 403; someone not signed in, 401, or
a browser is sent to `/login.html`.

Administrators invite people on the admin page (**Access**, then **People**)
or with `spaceweavectl users invite --email … --name … --role editor`. Either
gives a code the person chooses a password with at `/accept.html`; the admin
page also gives a link that fills it in. A
disabled person's sessions end and their tokens stop working at once. The last
active administrator can't be disabled or lose the role.

Sign-in is required by default. Turning on **anonymous viewing** in the access
settings lets anyone see approved floor plans, and nothing else.

## Single sign-on with OpenID Connect

People can sign in with their organisation account through an OpenID Connect
provider, such as Microsoft Entra ID, instead of a password kept here. Add the
provider on the admin page (**Access**, then **Single sign-on**); the sign-in
page then shows **Sign in with** its name.

### Microsoft Entra ID

1. In the Entra admin centre, **App registrations**, **New registration**. Under
   **Redirect URI** choose **Web** and enter the address the Single sign-on page
   shows: this server's address followed by `/auth/oidc/callback`, such as
   `https://spaceweave.example.com/auth/oidc/callback`.
2. From the app's **Overview**, copy the **Application (client) ID** and the
   **Directory (tenant) ID**.
3. **Certificates & secrets**, **New client secret**; copy its **Value**.
4. For roles by group: **Token configuration**, **Add groups claim**, **Security
   groups**. Each group is then sent by its **Object ID**.
5. On the Single sign-on page, add a provider with the issuer
   `https://login.microsoftonline.com/<tenant-id>/v2.0`, the client ID and the
   secret. Saving it checks the issuer at once.

To decide who may use it, set **Assignment required** on the app under
**Enterprise applications** and assign people or groups there.

### Accounts and roles

- A person's account is found by the provider's subject (`sub`), which never
  passes to anyone else. Their email comes from the `email` claim or, failing
  that, Entra's `preferred_username`.
- Someone the provider vouches for who has no account here gets one when
  **Make an account for anyone it signs in** is on; otherwise they must be
  invited first.
- **Sign people in to the account that already has their email address** links
  someone to an existing account, such as one invited earlier or the first
  administrator's, the first time they sign in. Turn it on only for a provider
  that owns the addresses it asserts, such as your own tenant.
- **Email domains** limit who may sign in at all.
- Roles: everyone signing in through the provider gets its default roles, and
  each mapped group adds its role. These are worked out again at every sign-in,
  so leaving a group takes its role away at the next one. Roles an
  administrator gives by hand stay. The last active administrator never loses
  the role this way. When Entra leaves the groups out because someone is in too
  many (more than 200), their roles stay as they were; assign only the groups
  that matter to the app to avoid it.

Every refusal is recorded in the audit log with its reason (an unknown account,
a domain not allowed, a token that didn't check out), while the person sees a
short explanation on the sign-in page.

The provider's issuer, and every address its discovery document names, must be
HTTPS; plain HTTP is allowed only on this machine, for a provider run alongside
in development. The client secret is kept in identity's database and never
shown again.

### Turning passwords off

Once a provider is on, **Sign-in settings** can turn password sign-in off.
Then only administrators may sign in with a password, so whoever runs the
server can always get back in when single sign-on breaks, and invitations can
no longer set one. The last provider that is on can't be turned off or removed
while passwords are off.

## Tokens

- **Personal tokens** (`swp_…`) act as their owner, with the owner's current
  roles; they stop working if the owner is disabled.
- **Application tokens** (`swa_…`) act as themselves, with the capabilities an
  administrator chose, for integrations that no person owns.

A token's secret is shown once, when it is made. Only its digest is stored.

```sh
spaceweavectl login              # paste a token; saved in ~/.config/spaceweave/credentials (0600)
spaceweavectl whoami
spaceweavectl tokens create --name ci --expires-in-days 90
SPACEWEAVECTL_TOKEN=swp_… spaceweavectl floorplans list
```

`SPACEWEAVE_API_TOKEN`, `SPACEWEAVE_OPERATOR_TOKEN` and
`SPACEWEAVECTL_OPERATOR_TOKEN` are retired: the server refuses to start with
either of its two set, and `spaceweavectl` refuses the third.

## Locked out

On the server, `spaceweave identity recover admin@example.com` prints a
one-time code the administrator sets a new password with at `/accept.html`. It
re-enables a disabled administrator and ends their sessions.

## Keeping identity in its own database

People, sessions and tokens are kept in `database.url` unless
`database.identityUrl` (or `SPACEWEAVE_IDENTITY_DATABASE_URL`) names another.
On a single server, keep the one SQLite file. In production, give identity its
own schema and login on the same PostgreSQL server, with no grants for the
product's login, so nothing outside identity can read password hashes or
sessions:

```sql
CREATE ROLE spaceweave LOGIN PASSWORD '…';
CREATE ROLE spaceweave_identity LOGIN PASSWORD '…';

CREATE SCHEMA identity AUTHORIZATION spaceweave_identity;
REVOKE ALL ON SCHEMA identity FROM PUBLIC;
ALTER ROLE spaceweave_identity SET search_path = identity;

-- The product's own tables stay in public, which identity's login doesn't need.
GRANT USAGE, CREATE ON SCHEMA public TO spaceweave;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
```

```sh
SPACEWEAVE_DATABASE_URL=postgres://spaceweave:…@db/spaceweave
SPACEWEAVE_IDENTITY_DATABASE_URL=postgres://spaceweave_identity:…@db/spaceweave?search_path=identity
```

Each login's migrations are recorded in its own schema's `schema_migrations`.
Where a security team asks for more separation, point
`SPACEWEAVE_IDENTITY_DATABASE_URL` at a separate database or server instead;
nothing else changes.
