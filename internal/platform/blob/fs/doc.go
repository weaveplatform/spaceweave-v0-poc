// Package fs is the local-disk blob backend: blobs live under a root
// directory at <root>/sha256/<ab>/<cd>/<hex>, and upload sessions under
// <root>/_uploads/<id>/, each a data file beside a state file.
//
// It is the default backend, for a single host and for development, and the
// one the acceptance tests use when they do not start an emulator.
//
// # Role
//
// Platform layer: implements platform/blob's Store on a directory. The
// composition root builds it from blob.fs.root. It imports only
// platform/blob and, on Windows, golang.org/x/sys/windows.
//
// # Invariants
//
//   - The layout above is persisted state. A store opened on an existing
//     root finds its blobs only at <root>/sha256/<ab>/<cd>/<hex>, so a
//     changed layout would start cleanly and then answer ErrNotFound for
//     every stored blob.
//   - A session directory holds the data file and the state file, which
//     records as JSON the size, the saved hasher state and the declared
//     SHA-256. The state is written to state.tmp and renamed over state. When
//     the state does not describe the data (a crash between the two writes,
//     or a damaged state file), the data is authoritative: resume rehashes it
//     rather than lose the session.
//   - Commit fsyncs the data, renames it into its shard and fsyncs the shard
//     directory; Windows cannot fsync a directory, and its rename is durable
//     when it returns. Content that is already stored is not written again.
//   - Windows behaviour lives in the _windows.go files. publish moves the
//     data with MoveFileEx and without REPLACE_EXISTING, because replacing a
//     blob can deny a concurrent reader access to it; a commit that loses
//     the race to another session's identical blob keeps the winner. A read
//     retries the brief sharing violation of a concurrent publication for up
//     to a second, and fails at once on any other error.
//   - Errors fs creates start "blob/fs:" or wrap a platform/blob sentinel.
//     Errors from platform/blob pass through unwrapped, as their texts
//     already start "blob:". Every text stays byte-identical.
//
// # Testing
//
// The blobtest contract runs on a temporary root. Unit tests inject failures
// through the package's OS variables, and the Windows-only tests cover
// publication over an existing blob and reads during a concurrent publish.
package fs
