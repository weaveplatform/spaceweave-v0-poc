# Access management

Every request to Spaceweave is decided by policies: who may take which
action on which resource, and under what conditions.

## Actions

A request is one **action**, named `service:Operation`, such as
`floorplans:ApproveFloorPlan` or `places:CreateSite`. Each action has an
access level (List, Read, Write or Permissions management) and the resource
types it applies to. The catalogue is one Go source, `internal/kernel/actions.go`; it is served at
`GET /api/v1/actions`, shown on the admin page's **Actions reference**, and
generates the Cedar schema [`spaceweave.cedarschema`](spaceweave.cedarschema)
(`UPDATE_CEDAR_SCHEMA=1 go test ./internal/identity/authz -run TestUnitSchemaIsCurrent`
rewrites it; the test fails while it is stale).

| Service | What it covers |
|---|---|
| `floorplans` | listing, opening, uploading, editing, retracing, deleting, approving and rejecting plans |
| `places` | the organisation, sites, buildings and floors, and putting plans on floors |
| `identity` | users, groups, policies, boundaries, guardrails, the simulator, tokens, single sign-on, sign-in settings |
| `events` | the audit log, the event catalogue, and event subscriptions with their deliveries |
| `branding` | the brand |
| `system` | runtime diagnostics |

## Resources and SRNs

Every resource has a Spaceweave Resource Name (SRN):
`srn:spaceweave:<service>:<account>:<resource>`. A place's SRN is its path
from the site down, so a policy can name a whole subtree:

```text
srn:spaceweave:places::organisation
srn:spaceweave:places::site/<siteId>/building/<buildingId>/floor/<floorId>
srn:spaceweave:floorplans::site/<siteId>/building/<buildingId>/floor/<floorId>/plan/<planId>
srn:spaceweave:floorplans::plan/<planId>                    (a plan on no floor)
srn:spaceweave:identity::user/<userId>
srn:spaceweave:identity::policy/<name>
srn:spaceweave:identity:spaceweave:policy/<name>            (Spaceweave managed)
srn:spaceweave:events::event-log                           (the audit log)
srn:spaceweave:events::event-subscription/<subscriptionId>
```

The API returns each record's `srn`, and the admin page and the floor plans
page show it. A plan's SRN follows it when it is put on another floor.

## Policies

A policy is JSON with a `Version` and a list of statements. Each statement
allows or denies actions on resources, optionally under conditions:

```json
{
  "Version": "2026-12-01",
  "Statement": [{
    "Sid": "ReviewGroundFloor",
    "Effect": "Allow",
    "Action": ["floorplans:ApproveFloorPlan", "floorplans:RejectFloorPlan"],
    "Resource": "srn:spaceweave:*::site/<siteId>/building/<buildingId>/floor/<floorId>/*",
    "Condition": {"DateLessThan": {"sw:CurrentTime": "2026-12-07T15:00:00Z"}}
  }]
}
```

- `Action` or `NotAction`, with `*` wildcards (`floorplans:Get*`, `*`),
  matched without regard to case.
- `Resource`: SRNs, where `*` matches any characters, slashes included;
  `${sw:PrincipalId}` stands for the caller's own id.
- `Condition` operators: `StringEquals`, `StringNotEquals`, `StringLike`,
  `StringNotLike`, `Bool`, `DateGreaterThan`, `DateLessThan`, and the set
  qualifiers `ForAnyValue:StringEquals`, `ForAllValues:StringEquals` and
  `ForAllValues:StringNotEquals` on the multi-valued key.
- Condition keys: `sw:CurrentTime`, `sw:PrincipalType` (`user`,
  `application`, `anonymous`), `sw:AuthMethod` (`session`, `token`,
  `anonymous`), `sw:PrincipalSrn`, `sw:PrincipalGroups` (multi-valued) and
  `sw:SecureTransport`.

There are three kinds:

- **Spaceweave managed policies** are defined in code
  (`internal/identity/policy/managed.go`) and can't be changed:
  `AdministratorAccess`, `ReadOnlyAccess`, `ViewOnlyAccess`,
  `FloorPlansFullAccess`, `FloorPlansReviewerAccess`, `PlacesFullAccess`,
  `IdentityFullAccess`, `BrandingFullAccess`, `SystemReadOnlyAccess`,
  `PersonalTokensAccess`, and the guardrail `FullAccessGuardrail`.
- **Customer managed policies** keep up to five versions, one of them the default; making an older one the default rolls back. A
  policy can't be deleted while attached.
- **Inline policies** belong to one user, group or application token.

Managed policies are attached to users, groups and application tokens. A
user or token can also have a
**permissions boundary**:
a managed policy that is the most it may do.

**Guardrails** set the limits of what anyone can do at the organisation or
at a site; a guardrail is a policy whose kind is `guardrail`. A guardrail
doesn't give access on its own: a request is only allowed when the person's
own policies allow it and every guardrail above that place permits it. So a
guardrail that only denies starts with an "allow everything" statement;
`FullAccessGuardrail` is that statement on its own, to attach alongside
guardrails that deny specific actions.

### Validation

Every policy is checked before it is stored, and `POST /operator/v1/policy-validation` returns the findings while a
policy is being written. Findings are `ERROR` (the policy is refused:
unknown actions or services, an invalid SRN, an unknown condition key or
operator, a value of the wrong type, `Action` with `NotAction`, a duplicated
`Sid`) and `SECURITY_WARNING` (`Allow` of `*` on `*`, `Allow` with
`NotAction`, a service-wide wildcard on every resource). Warnings don't stop
a policy being saved.

## How a request is decided

In order:

1. By default, everything is denied.
2. An explicit `Deny` in any policy that applies (identity, boundary or
   guardrail) denies.
3. A guardrail at the organisation, and at the site the resource is in, must
   allow it.
4. The principal's boundary, if it has one, must allow it.
5. Some identity policy (attached, inline, or a group's) must allow it.

The policies are compiled to [Cedar](https://www.cedarpolicy.com/) and
decided by `cedar-go` (`internal/identity/authz`). An `Allow` statement is a
`permit`, a `Deny` a `forbid`, and a boundary or guardrail is also one
`forbid … unless { <any of its allows> }`, so Cedar's own rule, that a forbid
wins and nothing is allowed without a permit, is exactly the list above.
Action wildcards are expanded against the catalogue when compiling; resource
patterns become `resource.srn like "…"`; conditions read `context`. Every
decision names its reasons: the policy, its version and the statement's
`Sid`. The policy simulator shows the Cedar each decision used.

Lists are filtered by deciding each candidate on its own SRN: someone
allowed `floorplans:ListFloorPlans` only on London's subtree lists only
London's plans, and the places tree shows only the places one may list, with
the sites and buildings above them.

## The policy simulator and access advisor

`POST /api/v1/policy-simulator` (the admin page's **Policy simulator**)
decides actions on resources as a user, group or token would make them, at a
chosen time and sign-in method, without changing anything. A group is simulated as a member holding only that group.

Each allowed request records when the action was last used, at most once a
minute per principal and action; a person's or token's **Access advisor**
tab shows it, to find and remove permissions nobody uses. Use is recorded
per person, not per policy, so a group's **Access advisor** shows when any
member last used each action the group's policies allow, whichever of their
policies allowed it.

## The demo

`make demo` seeds a server with:

| Who | Holds | So |
|---|---|---|
| Sam | the Administrator group (`AdministratorAccess`) | everything |
| Priya | the `london-facilities` group, with the customer managed `LondonFacilitiesAccess` (`places:*`, `floorplans:*` on London's subtree) | runs London; sees nothing of Manchester |
| Raj | inline `EditFloorL3` | edits, retraces and reviews plans on London L3 only |
| Mia | inline `ManchesterReviewer` | reads Manchester; approves or rejects on its ground floor for two hours |
| `lobby-kiosk` | `FloorPlansFullAccess`, with `ReadOnlyAccess` as its boundary | reads only |

The organisation has the guardrail `DenyPlanDeletion`: only members of the
administrator group may delete plans (`ForAllValues:StringNotEquals` on
`sw:PrincipalGroups`). Sign-in details are written to
`.demo/generated/.demo-accounts`; `make demo-serve` serves it.

In Docker, the `demo` profile seeds the volume once before serving;
`SPACEWEAVE_PORT` picks the host port:

```sh
SPACEWEAVE_PORT=8001 docker compose --profile demo up --build -d
docker compose exec spaceweave cat web/floorplan-iso/generated/.demo-accounts
docker compose --profile demo down -v   # to start again
```

## Limits

- Users, groups and tokens hold policies directly; there are no roles to
  take on for a while.
- Resources have no tags, and policies can't decide on them.
- Policies are attached to whoever acts, never to the resource acted on, and
  a statement can't name the resources it leaves out.
- The only policy variable is `${sw:PrincipalId}`.
- Resource patterns support `*` only, not `?`.
- Guardrails apply to administrators too, so a guardrail can lock everyone
  out. Try one in the policy simulator before attaching it.
- Validation checks the grammar, the actions, the SRNs and the condition
  keys; it doesn't look for unused or overly wide access across policies.

## Background

The model follows common cloud identity and access management practice.
