package acceptance

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// hookReceiver is a subscriber's endpoint: a chi server that answers
// with status and keeps each delivery that verifies against secret.
type hookReceiver struct {
	*httptest.Server
	mu       sync.Mutex
	status   int
	secret   string
	verified []delivered
	rejected []string
}

type delivered struct {
	id    string
	event struct {
		ID, Type, Actor, Subject string
		Sequence                 int64
		Data                     json.RawMessage
	}
}

func newHookReceiver(t *testing.T, status int) *hookReceiver {
	h := &hookReceiver{status: status}
	r := chi.NewRouter()
	r.Post("/events", func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		h.mu.Lock()
		defer h.mu.Unlock()
		if err := verifyDelivery(h.secret, req.Header, body); err != nil {
			h.rejected = append(h.rejected, err.Error())
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if h.status >= 300 {
			w.WriteHeader(h.status)
			return
		}
		var d delivered
		d.id = req.Header.Get("webhook-id")
		_ = json.Unmarshal(body, &d.event)
		h.verified = append(h.verified, d)
		w.WriteHeader(h.status)
	})
	h.Server = httptest.NewServer(r)
	t.Cleanup(h.Close)
	return h
}

func (h *hookReceiver) set(secret string, status int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.secret, h.status = secret, status
}

// await is the first verified delivery of eventType, waiting for the
// server's relay and sender.
func (h *hookReceiver) await(t *testing.T, eventType string) delivered {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		h.mu.Lock()
		for _, d := range h.verified {
			if d.event.Type == eventType {
				h.mu.Unlock()
				return d
			}
		}
		h.mu.Unlock()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t.Fatalf("no verified %s; rejected %v", eventType, h.rejected)
	return delivered{}
}

// verifyDelivery checks a delivery as the documentation tells a receiver
// to: written here from the documented scheme, not with the server's
// code, so the two are checked against each other.
func verifyDelivery(secret string, h http.Header, body []byte) error {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil || !strings.HasPrefix(secret, "whsec_") {
		return fmt.Errorf("secret %q", secret)
	}
	ts, err := strconv.ParseInt(h.Get("webhook-timestamp"), 10, 64)
	if err != nil || time.Since(time.Unix(ts, 0)).Abs() > 5*time.Minute {
		return fmt.Errorf("timestamp %q", h.Get("webhook-timestamp"))
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(h.Get("webhook-id") + "." + h.Get("webhook-timestamp") + "."))
	mac.Write(body)
	want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	for _, got := range strings.Fields(h.Get("webhook-signature")) {
		if hmac.Equal([]byte(got), []byte(want)) {
			return nil
		}
	}
	return fmt.Errorf("no signature of %q matches", h.Get("webhook-signature"))
}

// subscribe makes a subscription to the receiver for patterns and tells
// the receiver its secret.
func subscribe(t *testing.T, base, cookie string, h *hookReceiver, status int, patterns ...string) string {
	t.Helper()
	types, _ := json.Marshal(patterns)
	r := send(t, base, call{
		method: "POST", path: "/operator/v1/event-subscriptions", cookie: cookie, guard: true,
		body: fmt.Sprintf(`{"url":%q,"description":"Acceptance","eventTypes":%s}`, h.URL+"/events", types),
	})
	var out struct {
		Secret       string
		Subscription struct{ ID string }
	}
	if r.status != http.StatusCreated || json.Unmarshal(r.body, &out) != nil || !strings.HasPrefix(out.Secret, "whsec_") {
		t.Fatalf("subscribe: %s", r)
	}
	h.set(out.Secret, status)
	return out.Subscription.ID
}

type auditItem struct {
	Event struct {
		Type, Actor, Subject string
		Data                 json.RawMessage
	}
	Summary, ActorName, Outcome string
}

// auditLog is the audit log's first page under query, waiting until it
// holds at least one event.
func auditLog(t *testing.T, base, cookie string, query url.Values) []auditItem {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		r := send(t, base, call{method: "GET", path: "/operator/v1/events?" + query.Encode(), cookie: cookie})
		var page struct{ Events []auditItem }
		if r.status != http.StatusOK || json.Unmarshal(r.body, &page) != nil {
			t.Fatalf("audit log: %s", r)
		}
		if len(page.Events) > 0 || time.Now().After(deadline) {
			return page.Events
		}
	}
}

// awaitDelivery is a subscription's delivery of eventType once its status
// is want.
func awaitDelivery(t *testing.T, base, cookie, sub, eventType, want string) string {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		r := send(t, base, call{method: "GET", path: "/operator/v1/event-subscriptions/" + sub + "/deliveries", cookie: cookie})
		var page struct {
			Deliveries []struct {
				ID, EventType, Status string
				AttemptLog            []struct{ Status int }
			}
		}
		if r.status != http.StatusOK || json.Unmarshal(r.body, &page) != nil {
			t.Fatalf("deliveries: %s", r)
		}
		for _, d := range page.Deliveries {
			if d.EventType == eventType && d.Status == want {
				return d.ID
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s delivery of %s: %s", want, eventType, r)
		}
	}
}
