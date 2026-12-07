package acceptance

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// setupCode is the code every test server is started with, through
// SPACEWEAVE_SETUP_CODE, so a test can claim it without reading the file.
const setupCode = "acceptance-setup-code"

// adminPassword is the test administrator's password.
const adminPassword = "correct horse battery"

// call is one request to a test server: a bearer token or a session
// cookie, a JSON body, and the reply.
type call struct {
	method, path, body string
	token, cookie      string
	// guard sends X-Spaceweave, as the page and the SDK do on writes.
	guard bool
	// accept is the Accept header, such as text/html for a navigation.
	accept string
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func (r reply) String() string { return fmt.Sprintf("HTTP %d %s", r.status, r.body) }

// cookie is the session cookie the reply set, or "".
func (r reply) cookie() string {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if strings.HasSuffix(c.Name, "spaceweave_session") && c.Value != "" {
			return c.Name + "=" + c.Value
		}
	}
	return ""
}

func send(t *testing.T, base string, c call) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), c.method, base+c.path, strings.NewReader(c.body))
	if err != nil {
		t.Fatal(err)
	}
	if c.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.guard {
		req.Header.Set("X-Spaceweave", "1")
	}
	if c.accept != "" {
		req.Header.Set("Accept", c.accept)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	client := &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{status: res.StatusCode, header: res.Header.Clone(), body: body}
}

// claim sets up a fresh server's first administrator and returns a
// personal token of theirs.
func claim(t *testing.T, base string) string {
	t.Helper()
	r := send(t, base, call{
		method: "POST", path: "/api/v1/setup", guard: true,
		body: `{"code":"` + setupCode + `","name":"Ada Admin","email":"admin@example.test","password":"` + adminPassword + `"}`,
	})
	if r.status != http.StatusCreated || r.cookie() == "" {
		t.Fatalf("setup: %s", r)
	}
	return personalToken(t, base, r.cookie(), "acceptance")
}

// personalToken is a new personal token made with a session.
func personalToken(t *testing.T, base, cookie, name string) string {
	t.Helper()
	r := send(t, base, call{
		method: "POST", path: "/api/v1/me/tokens", cookie: cookie, guard: true,
		body: `{"name":"` + name + `"}`,
	})
	var issued struct{ Secret string }
	if r.status != http.StatusCreated || json.Unmarshal(r.body, &issued) != nil || issued.Secret == "" {
		t.Fatalf("token: %s", r)
	}
	return issued.Secret
}

// applicationToken is a new application token with the managed policies
// attached.
func applicationToken(t *testing.T, base, adminToken string, policies ...string) string {
	t.Helper()
	r := send(t, base, call{
		method: "POST", path: "/operator/v1/application-tokens", token: adminToken,
		body: `{"name":"acceptance"}`,
	})
	var issued struct {
		Secret string
		Token  struct{ ID string }
	}
	if r.status != http.StatusCreated || json.Unmarshal(r.body, &issued) != nil || issued.Secret == "" {
		t.Fatalf("application token: %s", r)
	}
	for _, p := range policies {
		a := send(t, base, call{
			method: "PUT", token: adminToken,
			path: "/operator/v1/principals/token/" + issued.Token.ID + "/attached-policies/" + p,
		})
		if a.status != http.StatusNoContent {
			t.Fatalf("attach %s: %s", p, a)
		}
	}
	return issued.Secret
}

// invite makes a person with roles and has them accept, returning their
// session cookie.
func invite(t *testing.T, base, adminToken, email string, roles ...string) string {
	t.Helper()
	rs, _ := json.Marshal(roles)
	r := send(t, base, call{
		method: "POST", path: "/operator/v1/users", token: adminToken,
		body: fmt.Sprintf(`{"email":%q,"name":"Test %s","roles":%s}`, email, roles[0], rs),
	})
	var invited struct {
		Invitation struct{ Code string }
	}
	if r.status != http.StatusCreated || json.Unmarshal(r.body, &invited) != nil {
		t.Fatalf("invite: %s", r)
	}
	r = send(t, base, call{
		method: "POST", path: "/api/v1/invitations/accept", guard: true,
		body: fmt.Sprintf(`{"code":%q,"password":%q}`, invited.Invitation.Code, adminPassword),
	})
	if r.status != http.StatusOK || r.cookie() == "" {
		t.Fatalf("accept: %s", r)
	}
	return r.cookie()
}

// authorized is req with the token, for the harness's raw requests.
func authorized(req *http.Request, token string) *http.Request {
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}
