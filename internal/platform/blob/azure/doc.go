// Package azure is the Azure Blob Storage backend. A blob is
// <prefix>sha256/<ab>/<hex> in one container. Each part of an upload is
// staged as a block: on the content key itself when the digest is declared
// up front, otherwise on a temporary blob that Commit copies into place with
// parallel Put Block From URL and one atomic Put Block List. Every commit
// carries If-None-Match: *.
//
// # Role
//
// Platform layer: implements platform/blob's Store, Signer and PartSizer on
// a container. The composition root builds the client with NewAPI from the
// blob.azure configuration and the store with New. Authentication is, in
// order of precedence: a connection string, a shared key, a SAS token, a
// given credential, a managed identity, or DefaultAzureCredential.
//
// # Outputs
//
//   - ClientConfig and NewAPI; CanSign, which decides from the
//     configuration alone whether the store can sign read URLs.
//   - API, the narrow SDK surface the store uses, so tests substitute a fake.
//   - Options and New; ErrConfig, ErrPrecondition, ErrBlockList,
//     ErrTooManyBlocks and ErrSeek; ObjectKey.
//
// # Invariants
//
//   - A blob is stored under its lowercase hex SHA-256 and is committed
//     under that name only after Commit has verified the digest, including
//     blocks staged there because the digest was declared. Walk lists only
//     <prefix>sha256/.
//   - A block ID is the standard base64 of the upload ID, '-' for a staged
//     block or '+' for a copy block, and a six-digit block number: 39 bytes
//     before base64. The format is frozen, because Azure requires every
//     block ID of one blob to have the same length, and blocks that
//     different sessions stage on one content key share that blob.
//   - A failed condition at commit, or a block list whose blocks a
//     concurrent commit discarded, is success only once the stored blob has
//     the size that was written; any other size fails the commit.
//   - Parts are buffered through platform/blob/session, and the session is
//     saved after every append. Its document holds the name the blocks are
//     staged on, how many there are, the phase and the ETag of the committed
//     temporary blob; the json tags of state and the phase values, "" while
//     staging and "copying" once the temporary blob is committed, are the
//     storage format, because a session saved by one process is resumed by
//     another. A retried Commit in the copying phase resumes the copy.
//   - The copy reads the temporary blob pinned to its ETag, at most
//     Concurrency ranges at once, and starts no new range after a failure.
//     Its source is authorised with a service SAS under a shared key, the
//     container's own SAS token, or an Entra ID bearer token.
//   - Abort deletes the temporary blob. Blocks staged on a content key are
//     left for Azure to discard after a week, because deleting that name
//     could remove another session's blocks or a committed blob.
//   - A missing blob is blob.ErrNotFound, and a missing container is
//     ErrConfig, so a misconfigured container never looks like an empty
//     store.
//   - A reader is pinned to the blob's ETag and opens it only when read and
//     again after a Seek, so the seek-to-end probe of http.ServeContent
//     costs no request. A read at the end returns io.EOF without a request,
//     because Azure answers a range past the end with 416.
//   - A storage URL is a read SAS for one blob, named explicitly, carrying
//     the file name and media type as rscd and rsct, with its start
//     backdated against clock skew: a service SAS under a shared key, or a
//     user delegation SAS under Entra ID, whose key is fetched once and
//     renewed when a SAS would expire within an hour of it. A SAS that the
//     longest key the service issues could not cover is refused rather than
//     signed to fail at storage. A store on a pre-issued SAS token signs
//     nothing.
//   - A CDN URL is a read SAS fixed to the current TTL-long window, with
//     rscc set to "public, max-age=<TTL>", placed on the Front Door
//     endpoint, so every client in one window gets the same URL and an edge
//     copy lasts at most the TTL. Front Door checks no
//     signature of its own, so there is no CDN route without a SAS the store
//     can mint. The store is never wrapped, so it keeps PartSizer, and New
//     refuses a Front Door whose origin path does not reach the container
//     and prefix.
//   - Errors the store creates start "blob/azure:", and those of
//     platform/blob pass through unwrapped, because their texts already name
//     their package. Every text stays byte-identical.
//
// # Testing
//
// The blobtest contract runs on an in-package fake (which models the block
// rules Azurite does not enforce) and on Azurite through testcontainers.
// The real-Azure tests skip unless SPACEWEAVE_TEST_AZURE_ACCOUNT and
// SPACEWEAVE_TEST_AZURE_CONTAINER are set; they use
// SPACEWEAVE_TEST_AZURE_ACCOUNT_KEY when it is set and Entra ID otherwise.
package azure
