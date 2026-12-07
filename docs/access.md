# Access: relationships decided by Cedar

Trial B of two. Every grant in spaceweave is a relationship,
`object#relation@subject`, read as "subject is relation of object":

| Relationship | Means |
| --- | --- |
| `site:london#administrator@group:london-facilities#member` | everyone in the london-facilities group administers London |
| `floor:l3#editor@user:usr_raj` | Raj edits plans on floor L3 |
| `plan:acme-draft#owner@user:usr_priya` | Priya uploaded that plan |
| `floor:l3#parent@building:b1` | L3 is in B1 (written by spaceweave from the places) |
| `organisation:default#plans.view@anonymous:*` | anyone may look (the sign-in setting) |

A subject is a person (`user:`), an application token (`application:`), or
everyone holding a relation of another object (`group:<id>#member`). A
relationship may end at `validUntil`; an ended one grants nothing and is
left in place for the record.

## Schema

The schema is code (`internal/identity/core/access.go`, version 1):

- **Types**: organisation; site, building and floor, each in the one above;
  plan, on a floor or, when on none, in the organisation; group.
- **Relations**: every role is a relation that can be held on the
  organisation or any site, building, floor or plan, by a person, an
  application or a group's members. Custom roles are custom relations.
  `owner` (plan only), `member` (group only) and `parent` (written by
  spaceweave) are built in.
- **Permissions**: what a relation grants on an object it grants on every
  object beneath it, along the parent relationships. Places carry
  `plans.view`, `plans.edit`, `plans.review` and `places.manage`. The
  organisation alone carries `identity.manage`, `branding.manage`,
  `system.view` and `tokens.own`.
- **Ownership**: whoever uploads a plan owns it; an owner always sees it and
  edits it while it is a draft.

`GET /operator/v1/access/schema` returns all of it, with the Cedar text.

## How a decision is made

The relationships are read into a graph whose nodes are subjects and
`object#relation` sets. A relationship is an edge from its subject to its
set; a relation's set has an edge to each capability set it grants; and
`parent#c` has an edge to `child#c`. Holding `c` on an object is reaching
`object#c`.

Cedar decides. Each node is a Cedar entity whose parents are the sets it
has an edge to, so `principal in resource.sets["plans.edit"]` is exactly
"the principal reaches plans.edit on the resource". The policies are fixed
text generated from the capabilities (`internal/identity/authz`): one permit
per capability, the owner's draft rule, and a forbid that keeps someone not
signed in to viewing. Administrators never write policy; relationships are
the data. Cedar skips a policy that errors, so any diagnostic error is a
deny.

Each decision comes back with the path: the relationships from the subject
to what it may do, which the Access pages show. ListObjects (`what can`) and
ListSubjects (`who can`) walk the same graph forwards and backwards; a test
checks them against Cedar's decision for every subject, capability and
object in a small estate.

## Enforcement

The route gate lets a request through when its principal holds the
capability somewhere. The handler then checks the record itself:

- every plan route checks the plan, with its status, so the owner rule
  applies; a plan the person may not see answers 404, one they may see but
  not change 403;
- the plan list, `/places`, and the operator's place tree show only what
  the person may see or manage, with the sites and buildings above it;
- creating a site needs `places.manage` on the organisation; a building,
  on its site; a floor, on its building; changing or deleting a place, on
  the place; putting a plan on a floor, on the floor.

`GET /api/v1/me/access` tells the pages what may be done to each plan, so
they hide what would be refused.

## Administration

Org administrators (`identity.manage` on the organisation) manage
relationships, on the admin page (Relationships, and each place's Access
tab) or through `/operator/v1/access/relationships`, `/check`, `/objects`,
`/subjects` and `/schema`. Nobody can grant themselves anything, directly or
through a group they are in, and the last person able to manage people
can't be removed. Every grant and removal is audited.

Single sign-on fills groups: each provider group becomes the group of the
same name in lower case with hyphens (`London Facilities` is
`group:london-facilities`), worked out again at each sign-in. Memberships an
administrator gave are left alone.

## Migration

`0004_relationships` moves each role assignment to a relationship on the
organisation, keeping whether an administrator or a provider gave it, and
turns anonymous viewing into its relationship. Application tokens issued
from now on hold their capabilities as relationships on the organisation;
tokens issued before hold nothing until reissued.

## Places live in a file

The workplace is a file, not the identity database, so a place change and
its parent relationships can't share a transaction. The gateway rewrites
the parent relationships after each place change, and `serve` rewrites them
at start-up, so a change made to the file by hand, or a rewrite lost to a
crash, is corrected at the next start.

## Demo

```sh
make demo-b                                  # places, plans, people and relationships
go run ./cmd/spaceweave --output .demo-b/generated --inbox .demo-b/inbox serve
```

Or in Docker, seeded before the server starts (`SPACEWEAVE_PORT` picks
another host port):

```sh
docker compose --profile demo up --build
```

Sign in at http://127.0.0.1:8000/login.html as any person in
`demo/acme-b.yaml`, which holds their emails and passwords:

| Person | Holds | Sees |
| --- | --- | --- |
| Sam | administrator on the organisation | everything; the admin page's Relationships, and each place's Access tab |
| Priya | member of london-facilities, which administers London; owns a draft on no floor | London only; may manage London's places; may edit her own draft but not approve it |
| Raj | editor on floor L3 | L3's plan only; may edit and review it; no admin page |
| Mia | viewer on Manchester; reviewer on floor G for two hours | Manchester only; Approve shows on G until the reviewer relationship ends |

## Known gaps

- Generated plan files under the site folder (`/<plan>/…`) are checked by
  the route gate only (`plans.view` somewhere), not per plan.
- Explaining a decision from the admin page knows no plan status, so the
  owner's draft rule shows there as a deny.
- Application tokens issued before the migration hold nothing until
  reissued.
- The schema is fixed in code; a custom relation is a custom role, so it
  can grant capabilities but not define new inheritance.
- Each request reads every relationship; fine for one organisation's
  thousands, not for millions.
