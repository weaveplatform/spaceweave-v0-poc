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
| `identity.manage` | people, roles, sign-in settings and application tokens |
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
