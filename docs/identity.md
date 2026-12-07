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

### Where a role holds: role assignments

Every permission comes from a **role assignment**: a role, given to a person,
a single sign-on group or an application token, at a place, optionally from
and until set times. The place is the organisation, a site, a building or a
floor, and a role holds there and everywhere beneath it: Editor at a site
edits every floor plan on its floors, and Editor at one floor edits only that
floor's plans. A plan on no floor yet is held from the organisation, so only
organisation-wide holders see it, and uploading a new plan needs `plans.edit`
across the organisation.

`identity.manage`, `branding.manage`, `system.view` and `tokens.own` aren't
anywhere in the place tree, so a role given below the organisation doesn't
give them, and a role made of nothing else can only be given to the
organisation. Roles chosen on the **People** page are organisation-wide; the
admin page's **Role assignments** section gives them at places and for set
times, removes them, and checks whether someone may do something somewhere,
naming the assignments that allow it. Nobody can give a role to themselves,
and the last organisation administrator can't be removed.

Each request is decided with [Cedar](https://www.cedarpolicy.com): each of
the caller's assignments is one permit, and the places are entities whose
parents are the places above them. Lists of plans and places show only what
the caller's assignments cover, and `GET /api/v1/floorplans/{id}/permissions`
says what they may do with one plan. The API is
`/operator/v1/role-assignments`, `/operator/v1/groups`,
`/operator/v1/access-check` and `/api/v1/me/permissions`.

`make demo` traces three drawings, makes a fresh server in `.demo` with two
sites, four people and assignments at different places, one of them ending
soon, and writes their sign-in details to `.demo/generated/.demo-accounts`;
`make demo-serve` serves it on <http://127.0.0.1:8000>.

Sign-in is required by default. Turning on **anonymous viewing** in the access
settings lets anyone see approved floor plans, and nothing else.

## Single sign-on

People can sign in with their organisation account instead of a password kept
here. On the admin page, open **Access**, then **Single sign-on**, then **Add
provider**, and choose your identity provider: **Microsoft Entra ID**, **Google
Workspace**, **Okta** or **Other OpenID Connect**. The form for each lists the
setup steps, with the redirect URI to register. The sign-in page then shows
**Sign in with** the provider's name.

The redirect URI is this server's address followed by `/auth/oidc/callback`,
such as `https://spaceweave.example.com/auth/oidc/callback`. To try it on your
own machine, open the admin page at `http://localhost:8000`, not
`127.0.0.1`: Entra accepts plain HTTP only for `localhost`.

### Microsoft Entra ID

1. In the Entra admin centre, **App registrations**, **New registration**, for
   accounts in this organisational directory only. Under **Redirect URI** choose
   **Web** and paste the redirect URI.
2. From the app's **Overview**, copy the **Application (client) ID** and the
   **Directory (tenant) ID**. The form builds the issuer,
   `https://login.microsoftonline.com/<tenant-id>/v2.0`, from the tenant ID.
3. **Certificates & secrets**, **New client secret**; copy its **Value**.
4. For roles by group: **Token configuration**, **Add groups claim**, **Security
   groups**. Map each group by its **Object ID**.

To decide who may use it, set **Assignment required** on the app under
**Enterprise applications** and assign people or groups there.

### Google Workspace

1. In the Google Cloud console, under **Google Auth Platform** (or **APIs &
   Services**), set the OAuth consent screen's audience to **Internal**.
2. Create an **OAuth client ID** for a **Web application** and add the redirect
   URI to its **Authorised redirect URIs**. Copy the client ID and secret.
3. Enter your **Workspace domains**. Anyone can make a personal Google account
   with an address at any domain, and Google calls the address verified, so a
   Google provider checks Google's `hd` claim (the Workspace or Cloud Identity
   organisation's domain), not the email address. A Google provider that makes
   accounts or matches them by email must name its domains.

Google's sign-in carries no groups. For roles by group, turn on **Read groups
from Google** and the server asks Google's Cloud Identity API for each person's
groups at sign-in:

1. In the Google Cloud project, enable the **Cloud Identity API**.
2. Create a service account. Give the form its JSON key, or leave the key blank
   when the server runs on Google Cloud as a service account of its own.
3. In the Google Admin console, **Account**, **Admin roles**, **Groups Admin**,
   assign the role to the service account. No domain-wide delegation is needed.
4. Map each group by its email address, such as `editors@example.com`.

Only groups someone is directly in count; following nested groups needs an
Enterprise or Cloud Identity Premium edition. If Google can't be asked, people
still sign in and their roles stay as they were, and the audit log says why.
**Check connection** tries the key.

### Okta

1. In the Okta Admin Console, **Applications**, **Create App Integration**,
   **OIDC - OpenID Connect**, **Web Application**. Add the redirect URI as a
   **Sign-in redirect URI**, keep the **Authorization Code** grant, and assign
   who may use it.
2. Copy the **Client ID** and **Client secret**, and enter your Okta domain,
   such as `example.okta.com`. Leave **Authorization server** blank for the org
   authorization server (issuer `https://example.okta.com`), or give a custom
   one's ID, such as `default`.
3. For roles by group with the org authorization server: on the **Sign On**
   tab, edit **OpenID Connect ID Token** and set the **Groups claim filter** to
   `groups`, **Matches regex**, `.*`. The `groups` scope is then asked for. With
   a custom authorization server, add a `groups` claim to its ID token instead.
   Map each group by its name.

### Any other OpenID Connect provider

Give the issuer URL (its discovery document is at
`<issuer>/.well-known/openid-configuration`), the client ID and the secret. For
roles by group, have the provider put a `groups` claim in the ID token; its
name can be changed under **Advanced**.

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
- **Email domains** limit who may sign in at all (for Google, by the `hd`
  claim).
- Roles: everyone signing in through the provider gets its default roles, and
  each mapped group adds its role. These are worked out again at every sign-in,
  so leaving a group takes its role away at the next one. Roles an
  administrator gives by hand stay. The last active administrator never loses
  the role this way. When Entra leaves the groups out because someone is in too
  many (more than 200), or Google's directory can't be read, their roles stay
  as they were; for Entra, assign only the groups that matter to the app to
  avoid it.

Every refusal is recorded in the audit log with its reason (an unknown account,
a domain not allowed, a token that didn't check out), while the person sees a
short explanation on the sign-in page.

The provider's issuer, and every address its discovery document names, must be
HTTPS; plain HTTP is allowed only on this machine, for a provider run alongside
in development. The client secret and any Google service account key are kept
in identity's database and never shown again.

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
