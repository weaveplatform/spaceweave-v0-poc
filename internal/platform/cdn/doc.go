// Package cdn signs CDN URLs for the cloud blob stores: CloudFront in
// front of S3, Cloud CDN in front of GCS, and Azure Front Door in front of
// Blob Storage. A store given a signer answers blob.ViaCDN with it.
//
// # Role
//
// Platform layer: URL signing only. It reads no configuration and makes no
// requests; the composition root builds a signer and hands it to a store.
//
// # Outputs
//
//   - Signer and Request, the interface the stores call.
//   - CloudFront, CloudCDN and FrontDoor with their configs and
//     constructors; SignCloudCDN; Expiry and Window, the time windows URLs
//     are issued on; ErrConfig.
//
// # Invariants
//
//   - A store with a CDN answers blob.ViaCDN with the signer's URL and is
//     never wrapped in a CDN decorator: a wrapper hides the store's other
//     interfaces, blob.PartSizer among them, which a caller would then
//     silently stop seeing.
//   - URLs are issued on time windows. Windows are TTL long and start on a
//     multiple of the TTL since the Unix epoch, and a URL issued in one
//     expires at the window's end plus the TTL, in whole seconds, because
//     every CDN states expiry in epoch seconds. So a URL lives between one
//     and two TTLs, and where the signature is deterministic (RSA, HMAC-SHA1
//     and the window-aligned SAS a FrontDoor carries) every client in a
//     window gets the same URL for a blob, which the edge can cache. An
//     ECDSA signature differs each time. A TTL under a second is refused.
//   - CloudFront and Cloud CDN sign the response overrides with the rest of
//     the URL, so an edge refuses a URL whose file name was edited. A space
//     in an override is sent as %20, never "+", which object stores read
//     literally.
//   - Covers refuses a store prefix that the CDN origin's path does not
//     contain, and the stores call it when they are built, so a CDN that
//     cannot reach a store's blobs fails at start. Sign and URL refuse a key
//     outside that path. Both refusals wrap ErrConfig.
//   - Every error text starts "cdn:" and stays byte-identical.
//
// # Testing
//
// The signers are checked against vectors computed outside Go from each
// provider's published algorithm, and end to end through cdntest's fake
// edges in front of a real blob store.
package cdn
