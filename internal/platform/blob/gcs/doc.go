// Package gcs is the Google Cloud Storage blob backend. A blob is the
// object <prefix>sha256/<ab>/<hex>. Each full part of an upload is written
// as its own object under the session's prefix, folded by compose before
// GCS's 32-source limit, and composed onto the content key at Commit with a
// must-not-exist precondition; the session tracks the CRC32C of the data
// and checks the composed result against it.
//
// # Role
//
// Platform layer: implements platform/blob's Store, Signer and PartSizer on
// a bucket. The composition root builds the client with NewAPI from the
// blob.gcs configuration (a service-account file, Application Default
// Credentials, or no authentication for an emulator) and the store with New.
//
// # Outputs
//
//   - ClientConfig and NewAPI; CanSign and SignsOverNetwork, which decide
//     from the configuration alone whether the store can sign URLs.
//   - API, Attrs and Source, the narrow SDK surface the store uses, so tests
//     substitute a fake.
//   - Options and New; ErrConfig, ErrPrecondition and ErrSeek; ObjectKey.
//
// # Invariants
//
//   - A blob is stored under its lowercase hex SHA-256, and an object
//     reaches that name only after Commit has verified the digest. Parts and
//     folds are named p-<n> and c-<n> from one sequence, under the session's
//     prefix, and Walk lists only <prefix>sha256/.
//   - A part or fold is recorded only once its write succeeded, and one
//     whose name is taken adopts the object there only when its size and
//     CRC32C match, so a part whose response was lost is retried safely and
//     other bytes are never adopted. Compose sources are pinned by
//     generation, so a source replaced since it was recorded fails the
//     compose.
//   - A composed object whose size or CRC32C does not match the session is
//     deleted at the generation that compose created, and the commit fails:
//     no blob stays under a content address it does not match.
//   - Parts are buffered through platform/blob/session, and the session is
//     saved after every append. Its document holds the fold and the parts
//     with their names, generations, sizes and CRC32C, the next sequence
//     number and the CRC32C of everything flushed; the json tags of parts and
//     object are the storage format, because a session saved by one process
//     is resumed by another.
//   - After a commit or an abort, every object left under the session's
//     prefix is deleted by listing it, which also covers emulators that
//     ignore DeleteSourceObjects and parts written but never recorded.
//   - Objects are written as application/octet-stream with no content
//     encoding, so GCS never transcodes one and ranged reads see the stored
//     bytes. A reader opens the object only when read and again after a
//     Seek, so the seek-to-end probe of http.ServeContent costs no request.
//   - A storage URL lasts at most 7 days, the V4 limit. A store that signs
//     through IAM signBlob issues storage URLs on TTL-long windows and
//     caches them, one per blob, response overrides and window, each with at
//     least the TTL left, at most 4096 of them, the least recently used
//     dropped first; a TTL over half the V4 limit or under a
//     second is signed afresh. CDN URLs are signed locally and never cached.
//   - A store with a CDN signer answers blob.ViaCDN itself and is never
//     wrapped, so it keeps PartSizer; New refuses a signer
//     whose origin path does not contain the prefix.
//   - A missing object is blob.ErrNotFound. Errors the store creates start
//     "blob/gcs:", and those of platform/blob pass through unwrapped, because
//     their texts already name their package. Every text stays
//     byte-identical.
//
// # Testing
//
// The blobtest contract runs on an in-package fake (which models
// preconditions, generations and the compose limit) and on
// fake-gcs-server through testcontainers. The real-GCS tests skip unless
// SPACEWEAVE_TEST_GCS_BUCKET is set; SPACEWEAVE_TEST_GCS_ACCESS_ID names
// the signing service account.
package gcs
