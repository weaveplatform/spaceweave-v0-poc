# Events, the audit log and event subscriptions

Every change in Spaceweave is recorded as an **event**: a person invited, a
site renamed, a floor plan approved, a request refused. The audit log is a
view of those events, and an event subscription sends them to a URL as they
happen. Reads are not events.

## The envelope

Each event has the same envelope, whichever module recorded it:

```json
{
  "specversion": "1.0",
  "id": "01939c5e-7b1a-7c3e-9a4f-2d6b8e0f1a2b",
  "sequence": 1042,
  "source": "/identity",
  "type": "spaceweave.identity.group.member_removed.v1",
  "subject": "srn:spaceweave:identity::group/london-facilities",
  "time": "2026-12-07T09:30:00.123Z",
  "datacontenttype": "application/json",
  "actor": "user/usr_4f…",
  "requestid": "req_6c1e…",
  "authmethod": "session",
  "sourceip": "192.0.2.10",
  "data": {"group": "london-facilities", "user": "usr_9a…"}
}
```

| Field | Meaning |
|---|---|
| `id` | Unique, time-ordered (a version 7 UUID). Use it to ignore a repeat. |
| `sequence` | The order events were recorded in, increasing. |
| `source` | The area: `/identity`, `/places`, `/floorplans` or `/events`. |
| `type` | `spaceweave.<area>.<object>.<verb>.v<N>`. A new version is a new type. |
| `subject` | The SRN of what changed (see [access](access/README.md#resources-and-srns)). |
| `actor` | Who: `user/<id>`, `token/<id>` (an application token), `sso/<provider>` for a sign-in refused before anyone was known, or `system` for Spaceweave itself. |
| `requestid` | The request that caused it, also returned as the `X-Request-Id` response header. A caller may send its own `X-Request-Id` (letters, digits and `._:-`, up to 64) to find its changes again. Every event a request causes shares it. |
| `authmethod` | How the actor signed in: `session`, `password`, `personal-token`, `application-token`, `sso`, a one-time code (`setup-code`, `invite-code`, `reset-code`), `server-console` or `system`. |
| `sourceip` | The address the request came from. |
| `data` | The type's own fields. Events keep ids, not names; the audit log shows names as they are now. An update carries `previous` with the old value of each field that changed, and only those. |

`GET /operator/v1/event-types` lists every type with its version and a
one-line description.

## The audit log

`GET /operator/v1/events` is the audit log, newest first, needing
`events:ListEvents`. Filter with `type` (an exact type or a prefix such as
`spaceweave.identity` or `spaceweave.identity.group`), `actor`, `subject` (an
SRN prefix, such as a site's, for everything under it), `since` and `until`.
Each item is the event with a sentence saying what happened, the actor's
and subject's names, and `outcome: "refused"` on a refusal. Pages are
`limit` long (50 by default, at most 200); pass `next` back as `cursor`. In
Go, `client.Events(ctx, params)` walks every page for you, newest first, as
an iterator of `(operator.EventItem, error)`:

```go
for item, err := range client.Events(ctx, &operator.ListEventsParams{Subject: &site}) {
	if err != nil {
		return err // a *sdk.Problem for a refusal, ErrPagination for a repeated cursor
	}
	fmt.Println(item.Summary)
}
```

The admin page's **Audit log** shows the same, with the filters, a badge on
refusals, and each event's full envelope on opening it.

### Refusals

`spaceweave.identity.access.denied.v1` records each request refused to
someone signed in: the action, the resource's SRN, and the reason:

| `reason` | Meaning |
|---|---|
| `no-allow` | No policy of theirs allows it. |
| `explicit-deny` | A `Deny` statement in their policies; `policy` and `statement` name it. |
| `guardrail` | A guardrail on the organisation or the site doesn't allow it. |
| `boundary` | Their permissions boundary doesn't allow it. |

Someone not signed in is asked to sign in rather than refused, and nothing is
recorded. A list that leaves out what one may not see is not a refusal.

## How events are recorded

Identity's changes and event subscriptions are tables in one database, with
the `events` table beside them. An event is written in the same transaction
as its change: both are kept, or neither. That is why the outbox and the
Events module's tables always live in identity's database
(`database.identityUrl` when it is set).

The places and floor plans are files, not tables, so there is no transaction
to share. Their events are written straight after the file is saved. If the
server stops between the two, or the database can't be written then, the
change stands without its event, and the server's log says so (`a change to
the places was saved but not recorded as an event`). This gap closes when
those modules keep their records in the database.

Commands run on the server (`spaceweave identity demo`, `identity recover`)
record their events too; they are sent to subscribers once the server runs.

## Event subscriptions

An event subscription sends events to a URL. **Event subscriptions** on the
admin page, the operator API under `/operator/v1/event-subscriptions`
(`events:*` actions) and the Go SDK (`pkg/sdk`, through the generated
operator client) all manage them.

- **URL**: `https://`, or `http://` to this machine for a receiver running
  beside the server. Redirects are not followed.
- **Event types**: each an exact type, an area's prefix ending `.*` (such as
  `spaceweave.floorplans.*` or `spaceweave.identity.group.*`), or `*` for all.
  A pattern that matches no type in the catalogue is refused.
- **On or off.** A subscription that is off sends nothing; its deliveries
  wait and go out when it is turned on again.
- **Signing secret**: shown once, when the subscription is made or the
  secret replaced.

**Send test event** sends a `spaceweave.events.subscription.tested.v1` event to
that subscription only.

### Deliveries and retries

Each matching event is POSTed as the JSON envelope, with
`Content-Type: application/json`. Any 2xx answer within 10 seconds is
success; anything else, or no answer, fails and is tried again after 5
seconds, 30 seconds, 3 minutes, 18 minutes, 1.8 hours, 10.8 hours and then
every 12 hours, until three days after the first try, when a last try is made
and the delivery has failed.

Delivery is **at least once** and **unordered**: a receiver may see an event
twice, or a later event first. Use `webhook-id` to ignore repeats and
`sequence` to put events in order.

Each subscription keeps a log of its latest deliveries and every attempt: when,
the answer's status, how long it took, and the error. **Redeliver** sends a
delivery again now, with a new three-day window.

**Redeliver** and **Send test event** are expensive operations: each calls
out to the subscriber, so each caller may make only a few a minute (30 by
default, `serve.rateLimits.expensive`); beyond that the server answers 429
with `Retry-After`.

A subscription whose every delivery has failed for three days is turned off,
with `disabledReason: "failing"`, and that is itself an event,
`spaceweave.events.subscription.disabled.v1`. Turning it on again starts
afresh.

### Verifying a delivery

Each delivery carries three headers, following the Standard Webhooks
signing scheme, so any library for that scheme can verify it:

| Header | Value |
|---|---|
| `webhook-id` | The event's `id`. |
| `webhook-timestamp` | When this attempt was signed, in Unix seconds. |
| `webhook-signature` | One or more space-separated `v1,<signature>`. |

The signature is the base64 HMAC-SHA256 of `<webhook-id>.<webhook-timestamp>.<body>`
with the secret's key: the base64 bytes after its `whsec_` prefix. To verify:

1. Refuse a `webhook-timestamp` more than five minutes from your clock.
2. Compute the signature over the raw body, before parsing it.
3. Accept if any signature in `webhook-signature` equals yours, compared in
   constant time.
4. Ignore a `webhook-id` you have already handled.

In Go, the SDK does all four but the last: `sdk.VerifyWebhook` checks the
timestamp (five minutes either way; `sdk.WithWebhookTolerance` changes it)
and the signatures, and returns the event. It refuses with an error wrapping
`sdk.ErrWebhook`: `ErrWebhookHeader`, `ErrWebhookTimestamp`,
`ErrWebhookSignature` or `ErrWebhookSecret`.

```go
// body is the raw request body: re-encoded JSON would not match.
event, err := sdk.VerifyWebhook(secret, r.Header, body, time.Now())
if errors.Is(err, sdk.ErrWebhook) {
	http.Error(w, "not verified", http.StatusUnauthorized)
	return
}
```

`sdk.WebhookHandler` wraps it as an `http.Handler`: it answers 401 to a
delivery that fails verification, 500 when your function returns an error
(so the delivery is tried again) and 204 otherwise.

```go
http.Handle("/spaceweave", sdk.WebhookHandler(secret,
	func(ctx context.Context, e *operator.Event) error {
		return handle(ctx, e) // ignore an e.Id you have already handled
	}))
```

### Replacing the secret

**Replace secret** makes a new one, shown once. For the next 24 hours every
delivery is signed with both, so a receiver can switch to the new secret
whenever it is ready within that day; after it, only the new one signs.

## Event types

| Area | Types |
|---|---|
| `identity` | `user.invited`, `user.created`, `user.updated`, `user.code_issued`, `user.recovered`, `user.password_set`, `user.signed_in`, `user.sso_linked`, `sign_in.refused`, `group.created`, `group.updated`, `group.deleted`, `group.member_added`, `group.member_removed`, `policy.created`, `policy.deleted`, `policy.version_created`, `policy.version_deleted`, `policy.default_version_set`, `principal.policy_attached`, `principal.policy_detached`, `principal.inline_policy_saved`, `principal.inline_policy_deleted`, `principal.boundary_set`, `principal.boundary_removed`, `guardrail.attached`, `guardrail.detached`, `token.created`, `token.revoked`, `identity_provider.created`, `identity_provider.updated`, `identity_provider.deleted`, `settings.updated`, `access.denied` |
| `places` | `organisation.updated`, `site.created`, `site.updated`, `site.deleted`, `building.created`, `building.updated`, `building.deleted`, `floor.created`, `floor.updated`, `floor.deleted`, `floor.plan_assigned`, `floor.plan_unassigned` |
| `floorplans` | `floor_plan.uploaded`, `floor_plan.conversion_started`, `floor_plan.tracing_started`, `floor_plan.submitted`, `floor_plan.failed`, `floor_plan.requeued`, `floor_plan.approved`, `floor_plan.rejected`, `floor_plan.retried`, `floor_plan.retrace_requested`, `floor_plan.file_attached`, `floor_plan.file_detached`, `floor_plan.edited`, `floor_plan.edit_discarded`, `floor_plan.published`, `floor_plan.deleted` |
| `events` | `subscription.created`, `subscription.updated`, `subscription.deleted`, `subscription.secret_rotated`, `subscription.disabled`, `subscription.tested` |

Each is `spaceweave.<area>.<type>.v1`. The catalogue is code: each type is
defined once, beside the module that records it, with its payload, its
description and its sentence (`internal/*/api/events.go`).

## Permissions

| Action | Allows |
|---|---|
| `events:ListEvents` | reading the audit log |
| `events:ListEventTypes` | reading the catalogue |
| `events:ListSubscriptions`, `events:GetSubscription`, `events:ListDeliveries` | seeing subscriptions and their delivery logs |
| `events:CreateSubscription`, `events:UpdateSubscription`, `events:DeleteSubscription` | managing subscriptions |
| `events:RotateSubscriptionSecret`, `events:TestSubscription`, `events:RedeliverEvent` | replacing secrets, testing and redelivering |

The managed policy `EventsFullAccess` holds them all; `IdentityFullAccess`
includes reading the audit log.
