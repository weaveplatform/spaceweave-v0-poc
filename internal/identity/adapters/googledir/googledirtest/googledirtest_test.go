package googledirtest_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/identity/adapters/googledir/googledirtest"
)

// The stand-in must refuse what Google would, or a reader that sends a
// broken request would pass its tests.
func TestUnitTheStandInRefusesBadRequests(t *testing.T) {
	d, err := googledirtest.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	do := func(method, path, body, auth string) int {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), method, d.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	for name, form := range map[string]url.Values{
		"another grant":  {"grant_type": {"client_credentials"}},
		"no assertion":   {"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {"x"}},
		"unsigned claim": {"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {"eyJhbGciOiJSUzI1NiJ9.e30.c2ln"}},
	} {
		if got := do(http.MethodPost, "/token", form.Encode(), ""); got != http.StatusBadRequest {
			t.Errorf("%s: HTTP %d", name, got)
		}
	}
	search := "/v1/groups/-/memberships:searchDirectGroups?query="
	if got := do(http.MethodGet, search+"x", "", ""); got != http.StatusUnauthorized {
		t.Errorf("no token: HTTP %d", got)
	}
	if got := do(http.MethodGet, search+url.QueryEscape("parent == 'x'"), "", "Bearer test-access-token"); got != http.StatusBadRequest {
		t.Errorf("a query without a member: HTTP %d", got)
	}
}
