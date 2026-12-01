// Package googledirtest is a stand-in for Google's token endpoint and
// Cloud Identity Groups API, for tests: it issues a token for a service
// account key it made, checks the key's signed assertion, and answers
// searchDirectGroups from groups a test sets.
package googledirtest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"sync"

	"github.com/go-chi/chi/v5"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// ServiceAccount is the email of the service account the key is for.
const ServiceAccount = "spaceweave@example-project.iam.gserviceaccount.com"

// Directory is the stand-in. Its URL is the Cloud Identity endpoint.
type Directory struct {
	URL string
	// Key is a service account key, as Google's console downloads it,
	// whose token endpoint is this stand-in.
	Key string
	srv *httptest.Server
	pub *rsa.PublicKey
	mu  sync.Mutex
	// groups are the groups of each member, by email.
	groups map[string][]string
	forbid bool
	// pageSize, when set, splits answers into pages of this many.
	pageSize int
	// Searches counts the group searches answered.
	Searches int
}

// New starts a stand-in. Close stops it.
func New() (*Directory, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("googledirtest: key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("googledirtest: key: %w", err)
	}
	d := &Directory{pub: &key.PublicKey, groups: map[string][]string{}}
	r := chi.NewRouter()
	r.Post("/token", d.token)
	r.Get("/v1/groups/-/memberships:searchDirectGroups", d.search)
	d.srv = httptest.NewServer(r)
	d.URL = d.srv.URL
	k, err := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "example-project", "private_key_id": "test-key",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": ServiceAccount, "client_id": "1", "token_uri": d.URL + "/token",
	})
	if err != nil {
		d.Close()
		return nil, fmt.Errorf("googledirtest: key: %w", err)
	}
	d.Key = string(k)
	return d, nil
}

// Close stops the stand-in.
func (d *Directory) Close() { d.srv.Close() }

// Member puts email directly in groups, replacing what it was in.
func (d *Directory) Member(email string, groups ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.groups[email] = groups
}

// Forbid makes searches answer 403, as for a service account without the
// role to search groups.
func (d *Directory) Forbid(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.forbid = on
}

// Pages splits answers into pages of n groups.
func (d *Directory) Pages(n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pageSize = n
}

const token = "test-access-token"

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// token answers the JWT bearer grant a service account key makes, once
// its assertion is signed by the key and names the account.
func (d *Directory) token(w http.ResponseWriter, r *http.Request) {
	refuse := func() { writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"}) }
	if r.ParseForm() != nil || r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		refuse()
		return
	}
	t, err := jwt.ParseSigned(r.PostForm.Get("assertion"), []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		refuse()
		return
	}
	var c struct {
		jwt.Claims
		Scope string `json:"scope"`
	}
	if t.Claims(d.pub, &c) != nil || c.Issuer != ServiceAccount || c.Scope == "" {
		refuse()
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 3600})
}

var member = regexp.MustCompile(`^member_key_id == '((?:[^'\\]|\\.)*)' && 'cloudidentity\.googleapis\.com/groups\.discussion_forum' in labels$`)

func (d *Directory) search(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+token {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if d.forbid {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "permission denied"})
		return
	}
	m := member.FindStringSubmatch(r.URL.Query().Get("query"))
	if m == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid query"})
		return
	}
	d.Searches++
	groups := d.groups[m[1]]
	from, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
	to, next := len(groups), ""
	if d.pageSize > 0 && from+d.pageSize < len(groups) {
		to, next = from+d.pageSize, strconv.Itoa(from+d.pageSize)
	}
	type key struct {
		ID string `json:"id"`
	}
	type relation struct {
		GroupKey key `json:"groupKey"`
	}
	out := []relation{}
	for _, g := range groups[min(from, len(groups)):to] {
		out = append(out, relation{GroupKey: key{ID: g}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"memberships": out, "nextPageToken": next})
}
