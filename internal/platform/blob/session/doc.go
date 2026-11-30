// Package session is the upload session shared by the object-store blob
// backends (s3, gcs, azure). Object stores cannot append, so each backend
// buffers appended bytes into parts and uploads a part whenever one is full.
//
// A Session holds what every backend needs: the size, the declared digest,
// the saved blob.Hasher state and the pending tail shorter than one part,
// plus a backend-specific document D (S3's multipart upload ID and part
// list, GCS's part objects, Azure's block count). It is persisted through a
// Store after every append.
//
// spaceweave receives each upload in a single HTTP request, so the
// composition root keeps sessions in process memory (NewMemory). A durable
// Store, such as a PostgreSQL table, is only needed if uploads must resume
// across requests or processes.
//
// # Role
//
// Platform layer, beside platform/blob, whose hasher, upload options and
// sentinels it uses. It imports platform/blob and the standard library.
//
// # Outputs
//
//   - Session[D], from Begin or Resume, with Append, Flush, Save, Live,
//     Verify and Forget; FlushFunc, which hands one part to the backend.
//   - Store, what a session is persisted through (Put, Get, Delete), and
//     Memory (NewMemory).
//
// # Invariants
//
//   - A session is saved after every append, also when the flush or the
//     read fails, so Size counts every byte read and hashed and the client
//     can continue from it. A part whose flush fails stays pending, and the
//     next Append or Commit retries it.
//   - Get of an unknown ID wraps blob.ErrUploadUnknown, and Delete of a
//     missing session succeeds. Resume of an
//     unknown, malformed or damaged session also wraps blob.ErrUploadUnknown:
//     there is no local copy of the uploaded parts to rehash, so the session
//     ends.
//   - The stored form is JSON, the record's fields and each backend's
//     document under its json tags. A session saved by one process is
//     resumed by another, so the encoding stays as it is.
//
// # Testing
//
// The unit tests cover flushing full parts and resuming, Verify, every
// failure path of Append, Resume of malformed or unknown sessions, and
// Memory's copy semantics. The s3, gcs and azure stores run the blob
// contract with their sessions kept in Memory.
package session
