package sdk

import "context"

// TokenSource gives the bearer token for a request: a personal (swp_…) or
// application (swa_…) token. It is asked before every call, so a source
// may rotate or refresh its token. An empty token sends none.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// StaticToken is a TokenSource that always gives the same token.
type StaticToken string

// Token is t.
func (t StaticToken) Token(context.Context) (string, error) { return string(t), nil }

// WithToken sends token to both APIs.
func WithToken(token string) Option { return WithTokenSource(StaticToken(token)) }

// WithTokenSource asks source for the token each call sends. The token
// goes only to the client's own origin and API namespaces: a redirect
// anywhere else is not followed.
func WithTokenSource(source TokenSource) Option { return func(c *Client) { c.tokens = source } }
