package sdk

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/events/core"
	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

const webhookBody = `{"specversion":"1.0","id":"evt_1","sequence":7,"source":"/events",` +
	`"type":"spaceweave.events.subscription.tested.v1","time":"2026-12-07T09:30:00Z","actor":"system","data":{}}`

// signed is a delivery signed by the server's own signer, under every
// secret given, as during a secret's replacement.
func signed(t *testing.T, at time.Time, body string, secrets ...string) http.Header {
	t.Helper()
	headers, err := core.Headers(secrets, "evt_1", at, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	header := http.Header{}
	for k, v := range headers {
		header.Set(k, v)
	}
	return header
}

func newSecret(t *testing.T) string {
	t.Helper()
	secret, err := core.NewSecret(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

func TestUnitVerifyWebhookRoundTrip(t *testing.T) {
	previous, current, other := newSecret(t), newSecret(t), newSecret(t)
	at := time.Unix(1_800_000_000, 0)
	header := signed(t, at, webhookBody, current, previous)
	for _, secret := range []string{current, previous, strings.TrimPrefix(current, "whsec_")} {
		event, err := VerifyWebhook(secret, header, []byte(webhookBody), at.Add(WebhookTolerance))
		if err != nil || event.Id != "evt_1" || event.Sequence != 7 || event.Type != "spaceweave.events.subscription.tested.v1" {
			t.Fatalf("%+v %v", event, err)
		}
	}
	missing := http.Header{}
	missing.Set(WebhookIDHeader, "evt_1")
	badStamp := signed(t, at, webhookBody, current)
	badStamp.Set(WebhookTimestampHeader, "soon")
	for _, tc := range []struct {
		name, secret, body string
		header             http.Header
		now                time.Time
		options            []WebhookOption
		want               error
	}{
		{"another secret", other, webhookBody, header, at, nil, ErrWebhookSignature},
		{"changed body", current, webhookBody + " ", header, at, nil, ErrWebhookSignature},
		{"stale", current, webhookBody, header, at.Add(WebhookTolerance + time.Second), nil, ErrWebhookTimestamp},
		{"future", current, webhookBody, header, at.Add(-WebhookTolerance - time.Second), nil, ErrWebhookTimestamp},
		{"narrower tolerance", current, webhookBody, header, at.Add(time.Minute),
			[]WebhookOption{WithWebhookTolerance(30 * time.Second)}, ErrWebhookTimestamp},
		{"missing headers", current, webhookBody, missing, at, nil, ErrWebhookHeader},
		{"bad timestamp", current, webhookBody, badStamp, at, nil, ErrWebhookTimestamp},
		{"bad secret", "whsec_!!", webhookBody, header, at, nil, ErrWebhookSecret},
		{"empty secret", "whsec_", webhookBody, header, at, nil, ErrWebhookSecret},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := VerifyWebhook(tc.secret, tc.header, []byte(tc.body), tc.now, tc.options...)
			if !errors.Is(err, tc.want) || !errors.Is(err, ErrWebhook) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := VerifyWebhook(current, signed(t, at, "not json", current), []byte("not json"), at); err == nil ||
		errors.Is(err, ErrWebhook) {
		t.Fatalf("a signed non-event: %v", err)
	}
}

func TestUnitWebhookHandler(t *testing.T) {
	secret := newSecret(t)
	var handled []string
	handler := WebhookHandler(secret, func(_ context.Context, event *operator.Event) error {
		if event.Actor == "fail" {
			return errors.New("busy")
		}
		handled = append(handled, event.Id)
		return nil
	})
	post := func(body string, header http.Header) int {
		req := httptest.NewRequest(http.MethodPost, "/hook", bytes.NewBufferString(body))
		for k, v := range header {
			req.Header[k] = v
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	now := time.Now()
	failing := strings.Replace(webhookBody, `"actor":"system"`, `"actor":"fail"`, 1)
	for _, tc := range []struct {
		name   string
		body   string
		header http.Header
		want   int
	}{
		{"verified", webhookBody, signed(t, now, webhookBody, secret), http.StatusNoContent},
		{"unsigned", webhookBody, http.Header{}, http.StatusUnauthorized},
		{"not an event", "[]", signed(t, now, "[]", secret), http.StatusBadRequest},
		{"handler fails", failing, signed(t, now, failing, secret), http.StatusInternalServerError},
		{"too large", strings.Repeat("x", maxWebhookBody+1), http.Header{}, http.StatusRequestEntityTooLarge},
	} {
		if got := post(tc.body, tc.header); got != tc.want {
			t.Errorf("%s: answered %d, want %d", tc.name, got, tc.want)
		}
	}
	if len(handled) != 1 || handled[0] != "evt_1" {
		t.Fatalf("handled %q", handled)
	}
}
