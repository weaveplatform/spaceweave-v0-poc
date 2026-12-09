# Stream diagnostics as Server-Sent Events, limited per caller and in time

Diagnostics that change over time are streamed one way, as Server-Sent
Events from an ordinary `GET`. The stream passes through the same
authentication, access policy (ADR 0038) and rate limiting as every other
operation, so it needs no route of its own past the middleware. The first is
`GET /operator/v1/runtime/resources`, which needs the same capability as the
rest of the runtime diagnostics.

Polling was rejected. Answering a poll with a graph needs a history kept by
the server, which costs memory whether or not anyone watches. Polling once a
second costs a request, an authentication and a rate limit token each time,
and still shows an empty graph when it opens. A stream samples only while
someone watches it.

WebSockets were rejected. Nothing is sent back to the server, OpenAPI cannot
describe a WebSocket, and one would need its own upgrade path past the
middleware and a new dependency.

In the contract the operation answers `text/event-stream` with a string
schema. OpenAPI 3.0 cannot type the items of a stream, so each event's data
schema is kept in components and named in the operation's description. Each
event has a type, `reading` or `end`, and an `id`, and the stream sends
`retry` first so a client knows how long to wait before reconnecting.

The limits are fixed. A stream sends one reading a second. After 10 minutes
it sends an `end` event and closes, and a client that still wants readings
opens another. A caller may hold 2 open streams; a third is refused with
`429 too-many-streams`. Opening a stream counts once against the `standard`
rate limit, as one request, however long it stays open. These are constants,
not configuration (R3).

When the server shuts down, every open stream sends `end` with
`reason: shutdown` and closes. Shutdown waits for open connections for at
most 5 seconds, and streams that ended themselves do not spend that time.

The payload uses plain, everyday words a reader needs no runtime knowledge
for, such as "memory in RAM", "memory clean-ups" and "tasks", rather than
the abbreviations of the language runtime. A later stream starts from this
record and does not reopen the choice.
