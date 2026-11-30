// Package s3 is the blob backend for Amazon S3 and S3-compatible stores
// such as MinIO. A blob is the object <prefix>sha256/<ab>/<hex>. Upload
// sessions buffer parts through platform/blob/session: a blob smaller than
// one part is written with a single PutObject, and a larger one through a
// multipart upload. Every write to a content key carries If-None-Match: *,
// so two sessions committing the same bytes end as one object.
//
// # Role
//
// Platform layer: implements platform/blob's Store, Signer and PartSizer on
// a bucket. The composition root builds the client with NewClient from the
// blob.s3 configuration and the store with New. Credentials come from the
// AWS default chain or a named profile, never from the configuration file.
//
// # Outputs
//
//   - ClientConfig and NewClient, which build an S3 client and presigner.
//   - API and PresignAPI, the narrow SDK surface the store uses, so tests
//     substitute a fake.
//   - Options and New; ErrConfig and ErrSeek; ObjectKey for CDN signers.
//
// # Invariants
//
//   - A blob is stored under its lowercase hex SHA-256, and an object
//     reaches that key only after Commit has verified the digest. A taken
//     content key is adopted only when the stored object has the size that
//     was written; any other size fails the commit and leaves the object
//     alone.
//   - The condition saves work and races but never guards correctness,
//     because a write over a content key stores the same bytes: a store that
//     ignores it (MinIO, on CopyObject) writes again, and a store that
//     refuses it as NotImplemented is written once more without it and is
//     not asked again.
//   - Parts are buffered through platform/blob/session, and the session is
//     saved after every append. Its document holds the multipart upload's
//     key and ID and each part's number and ETag; the json tags of multipart
//     and part are the storage format, because a session saved by one
//     process is resumed by another.
//   - A missing key is blob.ErrNotFound, and a finished or aborted multipart
//     upload is blob.ErrUploadUnknown.
//   - A store with a CDN signer answers blob.ViaCDN itself and is never
//     wrapped, so it keeps PartSizer; New refuses a signer
//     whose origin path does not contain the prefix. A presigned storage URL
//     lasts at most 7 days, SigV4's limit.
//   - A reader opens the object only when read and again after a Seek, so
//     the seek-to-end probe of http.ServeContent costs no request and a
//     ranged read costs one.
//   - Errors the store creates start "blob/s3:". Those of platform/blob and
//     platform/blob/session pass through unwrapped, because their texts
//     already name their package. Every text stays byte-identical.
//
// # Testing
//
// The blobtest contract runs on an in-package fake (which also models the
// conditional-write rules MinIO does not enforce) and on MinIO through
// testcontainers. The real-S3 tests skip unless SPACEWEAVE_TEST_S3_BUCKET
// is set; SPACEWEAVE_TEST_S3_REGION chooses the region.
package s3
