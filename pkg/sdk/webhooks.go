package sdk

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

// The headers an event subscription delivery is signed with.
const (
	WebhookIDHeader        = "webhook-id"
	WebhookTimestampHeader = "webhook-timestamp"
	WebhookSignatureHeader = "webhook-signature"
)

// WebhookTolerance is how far a delivery's timestamp may be from the
// receiver's clock, either way. It matches what the server documents for
// receivers (internal/events/core.Tolerance).
const WebhookTolerance = 5 * time.Minute

// webhookSecretPrefix starts a signing secret as the server shows it.
const webhookSecretPrefix = "whsec_"

// Errors from VerifyWebhook; each wraps ErrWebhook.
var (
	ErrWebhook          = errors.New("webhook not verified")
	ErrWebhookSecret    = fmt.Errorf("%w: signing secret is not base64 after whsec_", ErrWebhook)
	ErrWebhookHeader    = fmt.Errorf("%w: missing webhook-id, webhook-timestamp or webhook-signature", ErrWebhook)
	ErrWebhookTimestamp = fmt.Errorf("%w: timestamp outside the tolerance", ErrWebhook)
	ErrWebhookSignature = fmt.Errorf("%w: no signature matches", ErrWebhook)
)

// WebhookOption adjusts how VerifyWebhook checks a delivery.
type WebhookOption func(*webhookCheck)

type webhookCheck struct{ tolerance time.Duration }

// WithWebhookTolerance replaces WebhookTolerance, for a receiver whose
// clock is known to drift further.
func WithWebhookTolerance(tolerance time.Duration) WebhookOption {
	return func(c *webhookCheck) { c.tolerance = tolerance }
}

// VerifyWebhook checks an event subscription delivery and returns its
// event. The timestamp must be within the tolerance of now, and one of
// the space-separated v1 signatures must be the HMAC-SHA256, under the
// secret's key, of "<webhook-id>.<webhook-timestamp>.<body>". While a
// secret is being replaced the server signs with both, so a receiver
// holding either the old or the new secret accepts the delivery.
//
// body must be the raw request body: re-encoded JSON would not match.
// Delivery is at least once, so a receiver still ignores an event id it
// has already handled.
func VerifyWebhook(secret string, header http.Header, body []byte, now time.Time, options ...WebhookOption) (*operator.Event, error) {
	check := webhookCheck{tolerance: WebhookTolerance}
	for _, option := range options {
		option(&check)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, webhookSecretPrefix))
	if err != nil || len(key) == 0 {
		return nil, ErrWebhookSecret
	}
	id, stamp, signatures := header.Get(WebhookIDHeader), header.Get(WebhookTimestampHeader), header.Get(WebhookSignatureHeader)
	if id == "" || stamp == "" || signatures == "" {
		return nil, ErrWebhookHeader
	}
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return nil, ErrWebhookTimestamp
	}
	if d := now.Sub(time.Unix(seconds, 0)); d > check.tolerance || d < -check.tolerance {
		return nil, ErrWebhookTimestamp
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(id + "." + stamp + "."))
	_, _ = mac.Write(body)
	want := []byte("v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	matched := false
	for got := range strings.FieldsSeq(signatures) {
		// Every signature is compared, so the time taken does not say
		// which one, if any, matched.
		if hmac.Equal([]byte(got), want) {
			matched = true
		}
	}
	if !matched {
		return nil, ErrWebhookSignature
	}
	var event operator.Event
	if err := json.Unmarshal(body, &event); err != nil {
		return nil, fmt.Errorf("decode webhook event: %w", err)
	}
	return &event, nil
}

// maxWebhookBody bounds what WebhookHandler reads. A larger delivery is
// answered 413, which the server records and retries rather than drops.
const maxWebhookBody = 1 << 20

// WebhookHandler verifies each delivery and passes its event to handle.
// It answers 401 to a delivery that fails verification, 500 when handle
// returns an error, so the server tries again, and 204 otherwise.
func WebhookHandler(secret string, handle func(context.Context, *operator.Event) error, options ...WebhookOption) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
		if err != nil {
			http.Error(w, "body too large or unreadable", http.StatusRequestEntityTooLarge)
			return
		}
		event, err := VerifyWebhook(secret, r.Header, body, time.Now(), options...)
		switch {
		case errors.Is(err, ErrWebhook):
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		case err != nil:
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := handle(r.Context(), event); err != nil {
			http.Error(w, "not handled", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
