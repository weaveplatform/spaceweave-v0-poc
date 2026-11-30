package session

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/weaveplatform/spaceweave/internal/platform/blob"
)

// Store keeps encoded sessions between requests. Get returns an error
// wrapping blob.ErrUploadUnknown for an unknown ID; Delete of a missing
// session succeeds.
type Store interface {
	Put(ctx context.Context, id string, state []byte, size int64) error
	Get(ctx context.Context, id string) ([]byte, error)
	Delete(ctx context.Context, id string) error
}

// Memory is a Store in process memory. Sessions do not survive a restart;
// spaceweave receives each upload in one request, so that is enough.
type Memory struct {
	mu sync.Mutex
	m  map[string][]byte
}

// NewMemory returns an empty Memory.
func NewMemory() *Memory { return &Memory{m: map[string][]byte{}} }

// Put stores a copy of state.
func (m *Memory) Put(_ context.Context, id string, state []byte, _ int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.m[id] = slices.Clone(state)
	return nil
}

// Get returns a copy of the session.
func (m *Memory) Get(_ context.Context, id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.m[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", blob.ErrUploadUnknown, id)
	}
	return slices.Clone(st), nil
}

// Delete forgets a session.
func (m *Memory) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m, id)
	return nil
}
