package core_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/events/api"
	"github.com/weaveplatform/spaceweave/internal/events/core"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// The webhook signing scheme's own published example: a receiver built
// on any library for it accepts what Signature makes.
const (
	specSecret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	specID     = "msg_p5jXN8AQM9LWM0D4loKWxJek"
	specBody   = `{"test": 2432232314}`
	specSig    = "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
)

var specAt = time.Unix(1614265330, 0)

func TestUnitSignature(t *testing.T) {
	t.Parallel()
	sig, err := core.Signature(specSecret, specID, specAt, []byte(specBody))
	if err != nil || sig != specSig {
		t.Fatalf("%s %v", sig, err)
	}
	for _, bad := range []string{"MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "whsec_!!!", "whsec_"} {
		if _, err := core.Signature(bad, specID, specAt, nil); !errors.Is(err, core.ErrSecret) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	other, _ := core.NewSecret(bytes.NewReader(bytes.Repeat([]byte{1}, 32)))
	h, err := core.Headers([]string{other, specSecret}, specID, specAt, []byte(specBody))
	if err != nil || h["webhook-id"] != specID || h["webhook-timestamp"] != "1614265330" ||
		!strings.HasSuffix(h["webhook-signature"], " "+specSig) || strings.Count(h["webhook-signature"], "v1,") != 2 {
		t.Fatalf("headers %v %v", h, err)
	}
	if _, err := core.Headers([]string{"nope"}, specID, specAt, nil); !errors.Is(err, core.ErrSecret) {
		t.Fatalf("bad secret: %v", err)
	}
	// A receiver holding either secret accepts; one holding neither, or
	// hearing it late, or altered, refuses.
	for _, s := range []string{other, specSecret} {
		if err := core.Verify(s, h, []byte(specBody), specAt.Add(time.Minute)); err != nil {
			t.Errorf("verify: %v", err)
		}
	}
	third, _ := core.NewSecret(bytes.NewReader(bytes.Repeat([]byte{2}, 32)))
	for name, c := range map[string]struct {
		secret string
		body   string
		at     time.Time
		h      map[string]string
		want   error
	}{
		"other secret": {third, specBody, specAt, h, core.ErrSignature},
		"altered":      {specSecret, specBody + " ", specAt, h, core.ErrSignature},
		"late":         {specSecret, specBody, specAt.Add(core.Tolerance + time.Second), h, core.ErrTimestamp},
		"early":        {specSecret, specBody, specAt.Add(-core.Tolerance - time.Second), h, core.ErrTimestamp},
		"no timestamp": {specSecret, specBody, specAt, map[string]string{}, core.ErrTimestamp},
		"bad secret":   {"x", specBody, specAt, h, core.ErrSecret},
	} {
		if err := core.Verify(c.secret, c.h, []byte(c.body), c.at); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestUnitSecrets(t *testing.T) {
	t.Parallel()
	s, err := core.NewSecret(bytes.NewReader(bytes.Repeat([]byte{0xff}, 32)))
	if err != nil || !strings.HasPrefix(s, "whsec_") || len(s) != len("whsec_")+44 {
		t.Fatalf("%s %v", s, err)
	}
	if _, err := core.NewSecret(bytes.NewReader(nil)); err == nil {
		t.Fatal("a secret from nothing")
	}
	if h := core.Hint(s); h != "whsec_…"+s[len(s)-6:] || core.Hint("short") != "" {
		t.Fatalf("hint %q", h)
	}
	now := time.Now()
	later, earlier := now.Add(time.Hour), now.Add(-time.Hour)
	if got := core.Signers("a", "b", &later, now); len(got) != 2 || got[1] != "b" {
		t.Fatalf("overlap %v", got)
	}
	for _, got := range [][]string{core.Signers("a", "b", &earlier, now), core.Signers("a", "", &later, now), core.Signers("a", "b", nil, now)} {
		if len(got) != 1 || got[0] != "a" {
			t.Fatalf("no overlap %v", got)
		}
	}
}

func TestUnitMatch(t *testing.T) {
	t.Parallel()
	typ := "spaceweave.identity.group.member_removed.v1"
	for pattern, want := range map[string]bool{
		"*": true, typ: true, "spaceweave.*": true, "spaceweave.identity.*": true, "spaceweave.identity.group.*": true,
		"spaceweave.places.*": false, "spaceweave.identity": false, "spaceweave.identity.group.member_removed.v2": false,
		"spaceweave.ident*": false,
	} {
		if core.Match(pattern, typ) != want {
			t.Errorf("%s: %v", pattern, !want)
		}
	}
	if !core.Matches([]string{"spaceweave.places.*", typ}, typ) || core.Matches(nil, typ) {
		t.Fatal("matches")
	}
}

func TestUnitCheckSubscription(t *testing.T) {
	t.Parallel()
	types := []kernel.EventType{{Type: "spaceweave.places.site.created.v1"}}
	ok := api.SubscriptionInput{URL: "https://example.com/h", EventTypes: []string{"spaceweave.places.*"}}
	if p := core.CheckSubscription(ok, types); len(p) != 0 {
		t.Fatal(p)
	}
	for name, in := range map[string]api.SubscriptionInput{
		"no types":    {URL: ok.URL},
		"too many":    {URL: ok.URL, EventTypes: make([]string, core.MaxPatterns+1)},
		"unknown":     {URL: ok.URL, EventTypes: []string{"spaceweave.nope.*"}},
		"description": {URL: ok.URL, EventTypes: ok.EventTypes, Description: strings.Repeat("x", core.MaxDescription+1)},
		"url":         {URL: "ftp://example.com", EventTypes: ok.EventTypes},
	} {
		if p := core.CheckSubscription(in, types); len(p) == 0 {
			t.Errorf("%s passed", name)
		}
	}
	for raw, good := range map[string]bool{
		"https://example.com/h": true, "http://localhost:8080/h": true, "http://127.0.0.1/h": true, "http://[::1]/h": true,
		"http://example.com/h": false, "": false, strings.Repeat("x", core.MaxURL+1): false, "/relative": false,
		"https://u:p@example.com": false, "https://example.com/#f": false, "%zz": false,
	} {
		if (len(core.CheckURL(raw)) == 0) != good {
			t.Errorf("%q: %v", raw, core.CheckURL(raw))
		}
	}
}

func TestUnitRetrySchedule(t *testing.T) {
	t.Parallel()
	want := []time.Duration{5 * time.Second, 30 * time.Second, 3 * time.Minute, 18 * time.Minute, 108 * time.Minute, 648 * time.Minute, 12 * time.Hour, 12 * time.Hour}
	for i, w := range want {
		if got := core.Backoff(i + 1); got != w {
			t.Errorf("attempt %d: %v, want %v", i+1, got, w)
		}
	}
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if next, ok := core.NextAttempt(from, from, 1); !ok || !next.Equal(from.Add(5*time.Second)) {
		t.Fatalf("first retry %v %v", next, ok)
	}
	// Near the end of the window the last try is made as it closes.
	near := from.Add(core.RetryWindow - time.Hour)
	if next, ok := core.NextAttempt(from, near, 8); !ok || !next.Equal(from.Add(core.RetryWindow)) {
		t.Fatalf("last try %v %v", next, ok)
	}
	if _, ok := core.NextAttempt(from, from.Add(core.RetryWindow), 9); ok {
		t.Fatal("a try after the window")
	}
	// Following the schedule from the start, attempts span the window:
	// about three days, as the subscription page says.
	at, n := from, 1
	for {
		next, ok := core.NextAttempt(from, at, n)
		if !ok {
			break
		}
		at, n = next, n+1
	}
	if !at.Equal(from.Add(core.RetryWindow)) || n < 8 || n > 14 {
		t.Fatalf("%d attempts, the last at %v", n, at)
	}
}
