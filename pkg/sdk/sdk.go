// Package sdk calls Spaceweave's product and operator APIs.
//
// The generated clients are the reference: Client.API and Client.Operator
// have a …WithResponse method for every operation, taking and returning
// the contracts' own types. This package adds only what every call shares,
// in the transport under them: the origin and namespace a request may go
// to, the token, retries, idempotency keys, cost classes, Problem errors,
// and a few helpers (pages, webhooks, uploads).
//
//	r, err := c.API.GetFloorplanWithResponse(ctx, id)
//	if err != nil {
//		return err
//	}
//	if err := sdk.Check(r.HTTPResponse, r.Body); err != nil {
//		return err // a *Problem; errors.Is(err, sdk.ErrNotFound) and so on
//	}
//	plan := r.JSON200
package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
	"github.com/weaveplatform/spaceweave/pkg/client/operator"
)

const (
	APIPrefix      = "/api/v1"
	OperatorPrefix = "/operator/v1"
	RequestHeader  = "X-Spaceweave"
)

var (
	ErrEndpoint = errors.New(
		"endpoint must be an HTTP or HTTPS origin without credentials, path, query or fragment",
	)
	ErrScope      = errors.New("request is outside the configured API origin or namespace")
	ErrInput      = errors.New("invalid SDK input")
	ErrPagination = errors.New("server repeated a pagination cursor")
)

// DefaultTimeouts bound a call, its retries included, by the operation's
// cost class:
// expensive operations (uploads, conversions, the policy simulator) take
// longer than a page of JSON.
var DefaultTimeouts = map[Cost]time.Duration{
	CostStandard:  30 * time.Second,
	CostExpensive: 5 * time.Minute,
}

// DefaultConcurrency is how many operations of each class one client runs
// at once; a class it doesn't name is unlimited. One expensive operation
// at a time keeps a script from spending the caller's whole expensive
// allowance at once and being answered 429.
var DefaultConcurrency = map[Cost]int{CostExpensive: 1}

// Client exposes the generated clients over a transport that scopes,
// authenticates and retries each request. One token serves both APIs:
// what it may do is decided by the policies of the person or application
// it belongs to.
type Client struct {
	API      *api.ClientWithResponses
	Operator *operator.ClientWithResponses
	base     *url.URL
	http     *http.Client
	tokens   TokenSource
	retry    Retry
	timeouts map[Cost]time.Duration
	limits   map[Cost]int
	slots    map[Cost]chan struct{}
	// The clock, the jitter and the pause between attempts, replaced by
	// tests.
	now    func() time.Time
	random func() float64
	sleep  func(context.Context, time.Duration) error
}

// Option configures a client before its HTTP clients are constructed.
type Option func(*Client)

// WithHTTPClient uses a copy of client, keeping its transport, cookie jar
// and redirect policy. Its Timeout is the standard class's timeout unless
// WithTimeout sets one. Redirects remain confined to the selected API's
// origin and namespace.
func WithHTTPClient(client *http.Client) Option { return func(c *Client) { c.http = client } }

// WithRetry bounds retries. See Retry for which requests are retried.
func WithRetry(retry Retry) Option { return func(c *Client) { c.retry = retry } }

// WithTimeout bounds each call of an operation of the class, its retries
// included; 0 is no bound.
func WithTimeout(cost Cost, d time.Duration) Option {
	return func(c *Client) { c.timeouts[cost] = d }
}

// WithConcurrency runs at most n operations of the class at once; 0 is no
// limit.
func WithConcurrency(cost Cost, n int) Option { return func(c *Client) { c.limits[cost] = n } }

// New constructs a client of an origin such as http://127.0.0.1:8000.
func New(baseURL string, options ...Option) (*Client, error) {
	base, err := url.Parse(baseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" ||
		base.User != nil || strings.Trim(base.Path, "/") != "" || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return nil, ErrEndpoint
	}
	base.Path = ""
	c := &Client{
		base: base, http: &http.Client{}, retry: DefaultRetry,
		timeouts: map[Cost]time.Duration{}, limits: map[Cost]int{},
		now: time.Now, random: jitter, sleep: wait,
	}
	for _, option := range options {
		option(c)
	}
	if c.http == nil || c.retry.MaxAttempts < 1 || c.retry.InitialDelay < 0 ||
		c.retry.MaxDelay < c.retry.InitialDelay {
		return nil, fmt.Errorf("%w: HTTP client and retry settings", ErrInput)
	}
	for cost, d := range DefaultTimeouts {
		if _, set := c.timeouts[cost]; !set {
			c.timeouts[cost] = d
			if cost == CostStandard && c.http.Timeout > 0 {
				c.timeouts[cost] = c.http.Timeout
			}
		}
	}
	for cost, n := range DefaultConcurrency {
		if _, set := c.limits[cost]; !set {
			c.limits[cost] = n
		}
	}
	c.slots = map[Cost]chan struct{}{}
	for cost, n := range c.limits {
		if n > 0 {
			c.slots[cost] = make(chan struct{}, n)
		}
	}
	c.API, err = api.NewClientWithResponses(base.String()+APIPrefix,
		api.WithHTTPClient(c.transport(APIPrefix)))
	if err != nil {
		return nil, fmt.Errorf("construct product client: %w", err)
	}
	c.Operator, err = operator.NewClientWithResponses(base.String()+OperatorPrefix,
		operator.WithHTTPClient(c.transport(OperatorPrefix)))
	if err != nil {
		return nil, fmt.Errorf("construct operator client: %w", err)
	}
	return c, nil
}

func scoped(base, target *url.URL, prefix string) bool {
	return strings.EqualFold(base.Scheme, target.Scheme) &&
		strings.EqualFold(base.Host, target.Host) &&
		(target.Path == prefix || strings.HasPrefix(target.Path, prefix+"/"))
}

func (c *Client) transport(prefix string) transport {
	client := *c.http
	// Each class has its own timeout, set on the request's context; the
	// client's own would cut an expensive operation short.
	client.Timeout = 0
	redirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !scoped(c.base, req.URL, prefix) ||
			(via[0].Method != http.MethodGet && via[0].Method != http.MethodHead) {
			return http.ErrUseLastResponse
		}
		if redirect != nil {
			if err := redirect(req, via); err != nil {
				return err
			}
		} else if len(via) >= 10 {
			return http.ErrUseLastResponse
		}
		if !scoped(c.base, req.URL, prefix) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return transport{c: c, client: &client, prefix: prefix}
}

type transport struct {
	c      *Client
	client *http.Client
	prefix string
}

// Do sends req as the operation the table says it is.
func (t transport) Do(req *http.Request) (*http.Response, error) {
	c := t.c
	if !scoped(c.base, req.URL, t.prefix) {
		return nil, ErrScope
	}
	op := Lookup(req.Method, req.URL.EscapedPath())
	ctx, cancel := req.Context(), context.CancelFunc(func() {})
	if d := c.timeouts[op.Cost]; d > 0 {
		ctx, cancel = context.WithTimeout(ctx, d)
	}
	release, err := c.acquire(ctx, op.Cost)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("wait for a %s slot: %w", op.Cost, err)
	}
	done := func() { release(); cancel() }
	req = req.Clone(ctx)
	// A caller-supplied generated-client editor cannot send a credential
	// other than the client's own.
	req.Header.Del("Authorization")
	if c.tokens != nil {
		token, err := c.tokens.Token(ctx)
		if err != nil {
			done()
			return nil, fmt.Errorf("token: %w", err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	write := req.Method != http.MethodGet && req.Method != http.MethodHead
	if write {
		req.Header.Set(RequestHeader, "1")
	}
	if write && op.Idempotent && req.Header.Get(IdempotencyHeader) == "" {
		req.Header.Set(IdempotencyHeader, newIdempotencyKey())
	}
	resp, err := c.retry.do(c, req, t.client, op)
	if resp == nil {
		done()
		return nil, err
	}
	resp.Body = &releasing{ReadCloser: resp.Body, done: done}
	return resp, err
}

// acquire takes one of the class's slots, if it has a limit, and returns
// how to give it back.
func (c *Client) acquire(ctx context.Context, cost Cost) (func(), error) {
	slots := c.slots[cost]
	if slots == nil {
		return func() {}, nil
	}
	select {
	case slots <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-slots }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// releasing gives back the request's slot and timeout once its body is
// closed: the generated clients read and close every body, and a caller
// streaming a download closes it when done.
type releasing struct {
	io.ReadCloser
	once sync.Once
	done func()
}

func (r *releasing) Close() error {
	err := r.ReadCloser.Close()
	r.once.Do(r.done)
	return err //nolint:wrapcheck // the body's own error
}

func wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
