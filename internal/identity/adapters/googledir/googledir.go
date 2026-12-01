// Package googledir reads a Google Workspace or Cloud Identity person's
// groups from Google's Cloud Identity Groups API, since Google's ID token
// carries none.
//
// It asks searchDirectGroups, which every edition offers, so only the
// groups someone is directly in count; the nested search needs Enterprise
// or Cloud Identity Premium. It reads as a service account, with the key
// an administrator stored or, without one, the server's own Google
// credentials (as on Cloud Run or GKE with workload identity). Google
// lets a service account search groups once a super admin gives it the
// Groups Admin role; no domain-wide delegation is involved.
package googledir

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Endpoint is Google's Cloud Identity API.
const Endpoint = "https://cloudidentity.googleapis.com"

// Scope is the least Google accepts for searching groups.
const Scope = "https://www.googleapis.com/auth/cloud-identity.groups.readonly"

// Timeout bounds each request to Google.
const Timeout = 10 * time.Second

// maxPages bounds how many pages of groups are read for one person, so a
// directory that never stops paging can't hold up a sign-in.
const maxPages = 20

// ErrDirectory is Google's directory refusing or failing.
var ErrDirectory = errors.New("google directory")

// Options configure a Reader. Zero values take the defaults.
type Options struct {
	// Endpoint is the Cloud Identity API's base URL.
	Endpoint string
	// Client makes the requests, to Google's token endpoint too.
	Client *http.Client
}

// Reader implements identity.Directory.
type Reader struct {
	endpoint string
	client   *http.Client
	mu       sync.Mutex
	// sources keeps a token source per key, by the key's digest, so a
	// token is reused until it expires rather than fetched per sign-in.
	sources map[[32]byte]oauth2.TokenSource
}

// New makes a Reader.
func New(o Options) *Reader {
	if o.Endpoint == "" {
		o.Endpoint = Endpoint
	}
	if o.Client == nil {
		o.Client = &http.Client{Timeout: Timeout}
	}
	return &Reader{endpoint: strings.TrimSuffix(o.Endpoint, "/"), client: o.Client, sources: map[[32]byte]oauth2.TokenSource{}}
}

func (r *Reader) source(key string) (oauth2.TokenSource, error) {
	sum := sha256.Sum256([]byte(key))
	r.mu.Lock()
	defer r.mu.Unlock()
	if ts, ok := r.sources[sum]; ok {
		return ts, nil
	}
	// The token source outlives this request, so it gets a context of
	// its own that carries only the HTTP client.
	base := context.WithValue(context.Background(), oauth2.HTTPClient, r.client)
	var ts oauth2.TokenSource
	if key == "" {
		creds, err := google.FindDefaultCredentials(base, Scope)
		if err != nil {
			return nil, fmt.Errorf("%w: no service account key is stored, and this server has no Google credentials: %w", ErrDirectory, err)
		}
		ts = creds.TokenSource
	} else {
		cfg, err := google.JWTConfigFromJSON([]byte(key), Scope)
		if err != nil {
			return nil, fmt.Errorf("%w: the service account key: %w", ErrDirectory, err)
		}
		ts = cfg.TokenSource(base)
	}
	ts = oauth2.ReuseTokenSource(nil, ts)
	r.sources[sum] = ts
	return ts, nil
}

// answer is the part of a searchDirectGroups answer read here.
type answer struct {
	Memberships []struct {
		GroupKey struct {
			ID string `json:"id"`
		} `json:"groupKey"`
	} `json:"memberships"`
	NextPageToken string `json:"nextPageToken"`
}

// Groups are the email addresses, in lower case, of the groups email is
// directly in.
func (r *Reader) Groups(ctx context.Context, key, email string) ([]string, error) {
	ts, err := r.source(key) //nolint:contextcheck // a token source is kept across requests, so it can't take this one's context
	if err != nil {
		return nil, err
	}
	// The query is CEL; the email was checked as an address, and quotes
	// and backslashes are escaped all the same.
	quoted := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(email)
	query := "member_key_id == '" + quoted + "' && 'cloudidentity.googleapis.com/groups.discussion_forum' in labels"
	out := []string{}
	page := ""
	for range maxPages {
		q := url.Values{"query": {query}, "pageSize": {"500"}}
		if page != "" {
			q.Set("pageToken", page)
		}
		var a answer
		if err := r.get(ctx, ts, "/v1/groups/-/memberships:searchDirectGroups?"+q.Encode(), &a); err != nil {
			return nil, err
		}
		for _, m := range a.Memberships {
			if id := strings.ToLower(m.GroupKey.ID); id != "" {
				out = append(out, id)
			}
		}
		if page = a.NextPageToken; page == "" {
			return out, nil
		}
	}
	return nil, fmt.Errorf("%w: more than %d pages of groups for %s", ErrDirectory, maxPages, email)
}

// Check gets a token with key and searches the groups of a member that
// doesn't exist: an empty answer proves both the key and its role.
func (r *Reader) Check(ctx context.Context, key string) error {
	_, err := r.Groups(ctx, key, "spaceweave-check@invalid.invalid")
	return err
}

func (r *Reader) get(ctx context.Context, ts oauth2.TokenSource, path string, into any) error {
	tok, err := ts.Token()
	if err != nil {
		return fmt.Errorf("%w: no token for the service account: %w", ErrDirectory, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.endpoint+path, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDirectory, err)
	}
	tok.SetAuthHeader(req)
	res, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDirectory, err)
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: the service account may not search groups; "+
			"give it the Groups Admin role in the Google Admin console", ErrDirectory)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("%w: HTTP %d", ErrDirectory, res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(into); err != nil {
		return fmt.Errorf("%w: the answer: %w", ErrDirectory, err)
	}
	return nil
}
