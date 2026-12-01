// Package oidctest is an OpenID Connect provider for tests: discovery,
// keys, an authorization endpoint that signs in whoever the test says at
// once, and a token endpoint that checks the client, the redirect and the
// PKCE verifier before answering an ID token signed with a real RSA key.
// A test can make the ID token wrong in each way a relying party must
// notice, or have the provider refuse.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	jose "github.com/go-jose/go-jose/v4"
)

// Issuer is a running provider. Change its fields between sign-ins; they
// are read under its lock.
type Issuer struct {
	// URL is the issuer identifier, the server's address.
	URL                    string
	ClientID, ClientSecret string

	server *httptest.Server
	key    *rsa.PrivateKey
	other  *rsa.PrivateKey

	mu     sync.Mutex
	claims map[string]any
	tamper func(map[string]any)
	refuse string
	wrong  bool
	codes  map[string]grant
	now    func() time.Time
}

type grant struct {
	claims                     map[string]any
	redirect, challenge, nonce string
	tamper                     func(map[string]any)
	wrongKey                   bool
}

// New starts a provider for clientID and secret on this machine. Close
// stops it.
func New(clientID, secret string) (*Issuer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("oidctest: key: %w", err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("oidctest: key: %w", err)
	}
	i := &Issuer{
		ClientID: clientID, ClientSecret: secret, key: key, other: other,
		codes: map[string]grant{}, now: time.Now,
		claims: map[string]any{"sub": "subject-1", "email": "person@example.com", "name": "Pat Person"},
	}
	r := chi.NewRouter()
	r.Get("/.well-known/openid-configuration", i.discovery)
	r.Get("/keys", i.keys)
	r.Get("/authorize", i.authorize)
	r.Post("/token", i.token)
	i.server = httptest.NewServer(r)
	i.URL = i.server.URL
	return i, nil
}

// Close stops the provider.
func (i *Issuer) Close() { i.server.Close() }

// As makes the next sign-ins those of the person claims describe; sub,
// email and name are the usual ones, and groups a list of group ids.
func (i *Issuer) As(claims map[string]any) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.claims = maps.Clone(claims)
}

// Tamper changes the claims of the next ID tokens after they are made and
// before they are signed: an audience, issuer, expiry or nonce that a
// relying party must refuse. nil stops tampering.
func (i *Issuer) Tamper(fn func(claims map[string]any)) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.tamper = fn
}

// SignWithOtherKey has the next ID tokens signed by a key the provider
// doesn't publish, as a forger's would be.
func (i *Issuer) SignWithOtherKey(on bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.wrong = on
}

// Refuse makes the authorization endpoint answer this OAuth error, such
// as access_denied, instead of a code; "" stops refusing.
func (i *Issuer) Refuse(code string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.refuse = code
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (i *Issuer) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                i.URL,
		"authorization_endpoint":                i.URL + "/authorize",
		"token_endpoint":                        i.URL + "/token",
		"jwks_uri":                              i.URL + "/keys",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

func (i *Issuer) keys(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
		{Key: &i.key.PublicKey, KeyID: "test-key", Algorithm: string(jose.RS256), Use: "sig"},
	}})
}

func (i *Issuer) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Host == "" || q.Get("client_id") != i.ClientID {
		http.Error(w, "unknown client or redirect", http.StatusBadRequest)
		return
	}
	back := redirect.Query()
	back.Set("state", q.Get("state"))
	i.mu.Lock()
	defer i.mu.Unlock()
	switch {
	case i.refuse != "":
		back.Set("error", i.refuse)
	case q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "":
		back.Set("error", "invalid_request")
	case !strings.Contains(" "+q.Get("scope")+" ", " openid "):
		back.Set("error", "invalid_scope")
	default:
		code := rand.Text()
		i.codes[code] = grant{
			claims: maps.Clone(i.claims), redirect: redirect.String(), challenge: q.Get("code_challenge"),
			nonce: q.Get("nonce"), tamper: i.tamper, wrongKey: i.wrong,
		}
		back.Set("code", code)
	}
	redirect.RawQuery = back.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound) //nolint:gosec // a test provider: it sends the browser wherever the relying party under test asked
}

func (i *Issuer) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	id, secret, ok := r.BasicAuth()
	if ok {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	} else {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != i.ClientID || subtle.ConstantTimeCompare([]byte(secret), []byte(i.ClientSecret)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	i.mu.Lock()
	g, ok := i.codes[r.PostForm.Get("code")]
	delete(i.codes, r.PostForm.Get("code"))
	i.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !ok || r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("redirect_uri") != g.redirect ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	raw, err := i.sign(g)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": rand.Text(), "token_type": "Bearer", "expires_in": 3600, "id_token": raw,
	})
}

func (i *Issuer) sign(g grant) (string, error) {
	now := i.now()
	claims := maps.Clone(g.claims)
	claims["iss"], claims["aud"] = i.URL, i.ClientID
	claims["iat"], claims["exp"] = now.Unix(), now.Add(5*time.Minute).Unix()
	if g.nonce != "" {
		claims["nonce"] = g.nonce
	}
	if g.tamper != nil {
		g.tamper(claims)
	}
	key := i.key
	if g.wrongKey {
		key = i.other
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "test-key"))
	if err != nil {
		return "", fmt.Errorf("oidctest: signer: %w", err)
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("oidctest: claims: %w", err)
	}
	jws, err := signer.Sign(payload)
	if err != nil {
		return "", fmt.Errorf("oidctest: sign: %w", err)
	}
	return jws.CompactSerialize() //nolint:wrapcheck // go-jose names it
}

// ErrNoRedirect is an authorization request the provider didn't answer
// with a redirect.
var ErrNoRedirect = errors.New("oidctest: the provider did not redirect")

// SignIn does what a browser does at the provider: it follows authURL,
// where the provider signs in whoever As last named, and returns the
// address the provider sends the browser back to.
func (i *Issuer) SignIn(authURL string) (*url.URL, error) {
	client := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Get(authURL) //nolint:noctx // a test's browser
	if err != nil {
		return nil, fmt.Errorf("oidctest: %w", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusFound {
		return nil, fmt.Errorf("%w: HTTP %d", ErrNoRedirect, res.StatusCode)
	}
	return res.Location() //nolint:wrapcheck // net/http names it
}
