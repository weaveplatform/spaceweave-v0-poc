// Package blobtest is the contract every blob.Store backend must satisfy.
// Backends call Run from their own tests; each object-store backend runs it
// against an in-memory fake everywhere and against its emulator where Docker
// is available.
//
// # Role
//
// Platform layer, test support for platform/blob. Only tests import it. It
// imports platform/blob and the standard library.
//
// # Inputs
//
//   - newStore, which must return an empty store each time it is called.
//     Run calls it once per case, so no case sees another's blobs.
//   - Options. LargeSize is the size of the blob that exercises multi-part
//     paths; a backend that buffers into parts sets it above its part size,
//     and zero means 3 MiB. FetchPresigned makes the sign case GET the
//     signed URL over HTTP and check the body and the response overrides,
//     which only a real object store answers.
//
// # Outputs
//
//   - Run: the contract, one subtest per case in name order: abort,
//     cancelled context, concurrent same bytes, delete and not found, digest
//     mismatch, empty blob, expected sha256, idempotent commit, invalid
//     digests, large blob, ranged reads, resume, round trip, sign and walk.
//     The sign case skips a store that does not sign storage URLs.
//   - Digest, the four digests of a byte slice and the oracle the cases
//     check against; Content, deterministic bytes for a seed; and Put, one
//     append and a commit. Other tests seed stores with them.
//   - ReadFaults, a store whose reads of a blob fail (ErrDropped, or the
//     error a test gives) from a chosen open on, as a store whose
//     connection drops does, for tests of how callers handle a storage
//     fault part-way through a read.
//
// # Testing
//
// The package has no tests of its own. Every backend runs Run: fs on a
// temporary directory; s3, gcs and azure on an in-memory fake, on MinIO,
// fake-gcs-server and Azurite where Docker runs Linux containers, and on the
// real clouds when their SPACEWEAVE_TEST_* variables are set.
package blobtest
