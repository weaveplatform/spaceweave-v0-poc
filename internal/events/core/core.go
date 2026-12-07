// Package core holds the Events module's rules: what a valid subscription
// is, which events it matches, how a delivery is signed, and when a failed
// one is tried again.
package core

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// Limits. They must match the contract (api/src/operator/paths-events.yaml)
// and js/admin/model.js.
const (
	MaxURL         = 2000
	MaxDescription = 200
	MaxPatterns    = 100
)

// Timing. Retries end RetryWindow after a delivery's first attempt; a
// subscription whose deliveries have all failed for FailingFor is turned
// off; a rotated secret keeps signing for SecretOverlap.
const (
	RetryWindow   = 72 * time.Hour
	FailingFor    = 72 * time.Hour
	SecretOverlap = 24 * time.Hour
	// Tolerance is how far a receiver should let a delivery's timestamp
	// be from its clock; documented for receivers, not enforced here.
	Tolerance = 5 * time.Minute
)

// SecretPrefix starts a signing secret: whsec_ then the key in base64, as
// the webhook signing scheme deliveries follow writes it.
const SecretPrefix = "whsec_"

// secretBytes is the key's length: as long as the HMAC's output.
const secretBytes = 32

// NewSecret is a new signing secret from random.
func NewSecret(random io.Reader) (string, error) {
	b := make([]byte, secretBytes)
	if _, err := io.ReadFull(random, b); err != nil {
		return "", fmt.Errorf("signing secret: %w", err)
	}
	return SecretPrefix + base64.StdEncoding.EncodeToString(b), nil
}

// ErrSecret is a signing secret not written by NewSecret.
var ErrSecret = errors.New("signing secret")

func key(secret string) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, SecretPrefix))
	if err != nil || !strings.HasPrefix(secret, SecretPrefix) || len(k) == 0 {
		return nil, ErrSecret
	}
	return k, nil
}

// Hint is the end of a secret, enough to tell two apart.
func Hint(secret string) string {
	if len(secret) < 8 {
		return ""
	}
	return SecretPrefix + "…" + secret[len(secret)-6:]
}

// Signature is one v1 signature: the base64 HMAC-SHA256, under secret's
// key, of "<id>.<timestamp>.<body>".
func Signature(secret, id string, at time.Time, body []byte) (string, error) {
	k, err := key(secret)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, k)
	_, _ = mac.Write([]byte(id + "." + strconv.FormatInt(at.Unix(), 10) + "."))
	_, _ = mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Headers are a delivery's signing headers: webhook-id, webhook-timestamp,
// and webhook-signature with a signature under each secret, space
// separated, so a receiver mid-rotation accepts either.
func Headers(secrets []string, id string, at time.Time, body []byte) (map[string]string, error) {
	sigs := make([]string, 0, len(secrets))
	for _, s := range secrets {
		sig, err := Signature(s, id, at, body)
		if err != nil {
			return nil, err
		}
		sigs = append(sigs, sig)
	}
	return map[string]string{
		"webhook-id":        id,
		"webhook-timestamp": strconv.FormatInt(at.Unix(), 10),
		"webhook-signature": strings.Join(sigs, " "),
	}, nil
}

// Errors from Verify.
var (
	ErrTimestamp = errors.New("webhook timestamp outside the tolerance")
	ErrSignature = errors.New("no webhook signature matches")
)

// Verify checks a delivery as a receiver should: the timestamp within
// Tolerance of now, and one of the signatures made with secret. It is
// what docs/events.md tells receivers to do and pkg/sdk.VerifyWebhook
// does; pkg/sdk tests that helper against Headers, so the two can't
// drift.
func Verify(secret string, headers map[string]string, body []byte, now time.Time) error {
	ts, err := strconv.ParseInt(headers["webhook-timestamp"], 10, 64)
	if err != nil {
		return ErrTimestamp
	}
	at := time.Unix(ts, 0)
	if d := now.Sub(at); d > Tolerance || d < -Tolerance {
		return ErrTimestamp
	}
	want, err := Signature(secret, headers["webhook-id"], at, body)
	if err != nil {
		return err
	}
	for got := range strings.FieldsSeq(headers["webhook-signature"]) {
		if hmac.Equal([]byte(got), []byte(want)) {
			return nil
		}
	}
	return ErrSignature
}

// Match reports whether pattern names eventType: "*" every type, an
// "<area>.*"-style prefix every type under it, otherwise exactly.
func Match(pattern, eventType string) bool {
	switch {
	case pattern == "*":
		return true
	case strings.HasSuffix(pattern, ".*"):
		return strings.HasPrefix(eventType, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == eventType
}

// Matches reports whether any of patterns names eventType.
func Matches(patterns []string, eventType string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool { return Match(p, eventType) })
}

// CheckSubscription lists what is wrong with in: its URL, and patterns
// that name no event type the catalogue has, which would otherwise
// silently send nothing.
func CheckSubscription(in api.SubscriptionInput, types []kernel.EventType) []string {
	p := CheckURL(in.URL)
	if len(in.Description) > MaxDescription {
		p = append(p, fmt.Sprintf("a description is at most %d characters", MaxDescription))
	}
	switch {
	case len(in.EventTypes) == 0:
		p = append(p, "choose at least one event type")
	case len(in.EventTypes) > MaxPatterns:
		p = append(p, fmt.Sprintf("choose at most %d event types; an area's * covers all of its types", MaxPatterns))
	}
	for _, pat := range in.EventTypes {
		if !slices.ContainsFunc(types, func(t kernel.EventType) bool { return Match(pat, t.Type) }) {
			p = append(p, fmt.Sprintf("%q names no event type; use a type from the catalogue, an area such as spaceweave.floorplans.*, or *", pat))
		}
	}
	return p
}

// CheckURL lists what is wrong with a delivery URL: https anywhere, or
// http to this machine, which only a receiver beside the server can be.
func CheckURL(raw string) []string {
	if raw == "" || len(raw) > MaxURL {
		return []string{fmt.Sprintf("a URL is 1 to %d characters", MaxURL)}
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "":
		return []string{"the URL must be a full address such as https://example.com/hooks"}
	case u.User != nil:
		return []string{"the URL must not hold a user name or password"}
	case u.Fragment != "":
		return []string{"the URL must not have a #fragment"}
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && loopback(u.Hostname()):
		return nil
	}
	return []string{"the URL must start https://, or http:// to this machine"}
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Backoff is how long after failed attempt n (from 1) the next is made:
// five seconds, then six times longer each time, at most twelve hours.
func Backoff(n int) time.Duration {
	d := 5 * time.Second
	for i := 1; i < n && d < 12*time.Hour; i++ {
		d *= 6
	}
	return min(d, 12*time.Hour)
}

// NextAttempt is when to try a delivery again after failed attempt n at
// now, its window having opened at from; ok is false once the window has
// closed. The last try is made as the window closes rather than skipped.
func NextAttempt(from, now time.Time, n int) (time.Time, bool) {
	end := from.Add(RetryWindow)
	if !now.Before(end) {
		return time.Time{}, false
	}
	next := now.Add(Backoff(n))
	if next.After(end) {
		next = end
	}
	return next, true
}

// Signers are the secrets a delivery at now is signed with: the current
// one, and the previous one while it still overlaps.
func Signers(current, previous string, previousUntil *time.Time, now time.Time) []string {
	out := []string{current}
	if previous != "" && previousUntil != nil && now.Before(*previousUntil) {
		out = append(out, previous)
	}
	return out
}
