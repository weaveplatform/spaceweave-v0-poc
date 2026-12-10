package dashboard

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/dashboard/api"
)

type cursorCodec struct {
	aead cipher.AEAD
}

func newCursorCodec() (cursorCodec, error) {
	var key [32]byte
	rand.Read(key[:])
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return cursorCodec{}, fmt.Errorf("create dashboard cursor cipher: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return cursorCodec{}, fmt.Errorf("create dashboard cursor envelope: %w", err)
	}
	return cursorCodec{aead: aead}, nil
}

func cursorBinding(person string, request api.PageRequest) ([]byte, error) {
	value, err := json.Marshal([5]string{
		"spaceweave dashboard cursor v1", person, string(request.Card), string(request.Bucket), request.Scope.SiteID,
	})
	if err != nil {
		return nil, fmt.Errorf("encode dashboard cursor scope: %w", err)
	}
	return value, nil
}

func (c cursorCodec) encode(person string, request api.PageRequest, key api.Key) (string, error) {
	binding, err := cursorBinding(person, request)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(key)
	if err != nil {
		return "", fmt.Errorf("encode dashboard cursor position: %w", err)
	}
	sealed := c.aead.Seal(nil, nil, payload, binding) //nolint:gosec // NewGCMWithRandomNonce generates and stores the nonce.
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (c cursorCodec) window(person string, request api.PageRequest) (api.Window, error) {
	if request.Limit < 0 || request.Limit > api.MaxLimit {
		return api.Window{}, api.ErrLimit
	}
	limit := request.Limit
	if limit == 0 {
		limit = api.DefaultLimit
	}
	window := api.Window{Limit: limit}
	if request.Cursor == "" {
		return window, nil
	}
	key, err := c.decode(person, request)
	window.After = key
	return window, err
}

func (c cursorCodec) decode(person string, request api.PageRequest) (api.Key, error) {
	sealed, err := base64.RawURLEncoding.Strict().DecodeString(request.Cursor)
	if err != nil || base64.RawURLEncoding.EncodeToString(sealed) != request.Cursor {
		return api.Key{}, api.ErrCursor
	}
	binding, err := cursorBinding(person, request)
	if err != nil {
		return api.Key{}, err
	}
	payload, err := c.aead.Open(nil, nil, sealed, binding)
	if err != nil {
		return api.Key{}, api.ErrCursor
	}
	var key api.Key
	if err := json.Unmarshal(payload, &key); err != nil || key.ID == "" {
		return api.Key{}, api.ErrCursor
	}
	return key, nil
}
