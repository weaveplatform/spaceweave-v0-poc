// Package blob is spaceweave's content-addressed binary store: the port
// every backend implements and the hashing and digest checks they share.
// Floor plan uploads, attached drawings and every generated artifact
// (plan.json, trace.json, overlay.png and the rest) are stored here, keyed
// by their lowercase hex SHA-256; PostgreSQL records which revision refers to
// which digest. The SHA-512, SHA-1 and MD5 are computed in the same pass and
// returned by Commit, for callers that record or verify them.
//
// Uploads are sessions rather than single calls so that a backend can write
// large files in parts: the bytes are appended, the digest is checked at
// Commit, and only then does the blob appear under its content key. One
// writer per session is assumed.
//
// Backends: blob/fs (local disk), blob/s3 (S3 and S3-compatible stores such
// as MinIO), blob/gcs (Google Cloud Storage) and blob/azure (Azure Blob
// Storage). The composition root chooses one from the blob section of the
// configuration. All are held to the same behaviour by blob/blobtest.
//
// # Role
//
// Platform layer. No module owns blob storage, so the port sits in the
// platform with the backends below it; modules depend on Store, never on a
// backend. It imports only the standard library and platform/httpkit.
//
// # Outputs
//
//   - Store and Upload, the contract every backend implements: begin,
//     resume, append, commit and abort an upload; open a blob for ranged
//     reads, stat, check, delete and walk. Info and Digests describe a blob.
//   - Signer, Via (ViaStorage, ViaCDN), SignOptions and SignedDisposition:
//     time-limited download URLs, so a client can fetch a blob straight from
//     the object store or a CDN.
//   - PartSizer, which backends that write fixed-size parts implement.
//   - UploadOption, UploadOptions, WithExpectedSHA256 and ResolveOptions,
//     for BeginUpload.
//   - Hasher, CopyHashed and Verify: the one-pass hashing and the digest
//     check that every backend shares.
//   - The validators ValidateSHA256, ValidateDigests and ValidUploadID, and
//     NewUploadID.
//   - The sentinels ErrNotFound, ErrDigestMismatch, ErrUploadUnknown,
//     ErrInvalidDigest, ErrCannotSign and ErrHasherState. Backends wrap
//     them, and callers test them with errors.Is.
//
// # Invariants
//
//   - A blob is keyed by its lowercase hex SHA-256, and ValidateSHA256
//     accepts nothing else. Backends build file and object names from that
//     digest and from upload IDs, so the validators are also the guard
//     against path traversal.
//   - SHA-512, SHA-1 and MD5 come from the same pass as the SHA-256, and
//     Commit returns all four. CopyHashed feeds the Hasher only the bytes a
//     backend stored, so after a short or failed write the session still
//     matches its content and the client continues from Size.
//   - One writer per upload session: the HTTP layer serialises a session's
//     requests. A session accepts appends from whoever presents its ID, so
//     NewUploadID draws IDs from crypto/rand.
//   - Committing content that is already stored succeeds and discards the
//     session, so the same bytes committed twice, or from two sessions at
//     once, end as one blob.
//   - The hasher state is persisted: fs keeps it in each session's state
//     file and the object-store backends in their saved sessions, and
//     UnmarshalBinary reads it back in a later request or process. Its
//     encoding (the SHA-256, SHA-512, SHA-1 and MD5 states, in that order,
//     each behind a two-byte big-endian length) must not change, and
//     TestUnitHasherStateKnownAnswer pins it. A change still compiles, and
//     a round trip within one build cannot see it. At run time the sessions
//     saved before it would no longer restore: fs rehashes their data and
//     carries on, while the object-store backends report ErrUploadUnknown
//     and the client starts the upload again.
//   - Error texts can reach API clients, so they stay stable.
//
// # Testing
//
// The unit tests cover the hasher's saved state (including a known-answer
// test that pins its encoding), the digest check, the validators and
// CopyHashed after short and failed writes. Every backend runs the
// blobtest contract.
package blob
