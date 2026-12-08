# Sign-in, users and tokens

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

## Users, groups and policies

What anyone may do is decided by policies; the whole model, with how a
request is decided and the policy grammar, is in
[access/README.md](access/README.md). In short:

- Every request is an **action** (`floorplans:ApproveFloorPlan`) on a
  **resource** named by its SRN
  (`srn:spaceweave:floorplans::site/<id>/building/<id>/floor/<id>/plan/<id>`).
  The actions reference on the admin page, and `GET /api/v1/actions`, list
  them all.
- **Users**, **user groups** and **application tokens** hold policies:
  Spaceweave managed policies (`AdministratorAccess`, `ReadOnlyAccess`,
  `FloorPlansFullAccess` and others), customer managed policies with up to
  five versions, and inline policies. Users and tokens can also have a
  **permissions boundary**.
- **Guardrails** set the limits of what anyone may do at the organisation or
  a site.
- Everything is denied unless a policy allows it; an explicit deny always
  wins.

The built-in groups have managed policies attached that can't be detached:
Administrator has `AdministratorAccess`, Editor has `FloorPlansFullAccess` and
`PersonalTokensAccess`, and Viewer has `ViewOnlyAccess`. A new group or
application token can do nothing until policies are attached to it. Someone a request isn't
allowed for is answered 403; someone not signed in, 401, or a browser is sent
to `/login.html`.

Administrators invite people on the admin page (**Access management**, then **Users**)
or with `spaceweavectl users invite --email … --name … --role editor`. Either
gives a code the person chooses a password with at `/accept.html`; the admin
page also gives a link that fills it in. A
disabled person's sessions end and their tokens stop working at once. The last
active administrator can't be disabled or lose the role.

Each group has its own page (**User groups**, then the group): its
**Members**, with when each joined; its **Permissions**, the managed and
inline policies everyone in it holds; and its **Access advisor**, when any
member last used each action the group's policies allow. **Add people**
adds several active people at once. Each addition and removal is recorded
in the audit log (`spaceweave.identity.group.member_added.v1`,
`spaceweave.identity.group.member_removed.v1`), and taking the last active
administrator out of Administrator is refused. The API is
`GET` and `POST /operator/v1/groups` (`listGroups`, `createGroup`),
`PUT` and `DELETE /operator/v1/groups/{groupId}?basedOn=<version>`
(`updateGroup`, `deleteGroup`; a built-in group answers 409), and for
members `GET` and `POST /operator/v1/groups/{groupId}/members`
(`{"userIds": [...]}`) and `DELETE /operator/v1/groups/{groupId}/members/{userId}`.
Each person has a page too, with their **Groups**, **Permissions** and
**Access advisor**.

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

Every refusal is recorded in the audit log
(`spaceweave.identity.sign_in.refused.v1`) with its reason (an unknown account,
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
  policies; they stop working if the owner is disabled.
- **Application tokens** (`swa_…`) act as themselves, with the policies and
  permissions boundary an administrator gave them, for integrations that no
  person owns.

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
