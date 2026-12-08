package sdk

import (
	"crypto/rand"
	"encoding/hex"
)

// IdempotencyHeader carries the key that lets the server recognise a
// retried write as the same request. The transport sends one with every
// write the contracts mark idempotent and keeps it across that call's
// retries; a caller may set its own, through a generated client's request
// editor, to carry it across calls.
const IdempotencyHeader = "Idempotency-Key"

func newIdempotencyKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read never fails
	return hex.EncodeToString(b)
}
