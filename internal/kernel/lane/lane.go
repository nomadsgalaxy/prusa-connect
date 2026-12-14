// Package lane carries marks the host puts on a command for the driver that
// runs it: a command no person is waiting for, and a command the printer has
// started. The host sets a mark and a driver reads it, and neither may import
// the other.
package lane

import (
	"context"
	"sync"
)

// Background marks a command no person is waiting for, such as a listing read
// to warm a cache. A driver that serialises commands may send a person's
// command ahead of it, until Promote says a person has started waiting on it
// after all. A driver that has one lane ignores the mark.
type Background struct {
	promoted chan struct{}
	once     sync.Once
}

// NewBackground returns a mark that has not been promoted.
func NewBackground() *Background {
	return &Background{promoted: make(chan struct{})}
}

type backgroundKey struct{}

// WithBackground returns ctx carrying b, which a driver reads with BackgroundOf.
func WithBackground(ctx context.Context, b *Background) context.Context {
	return context.WithValue(ctx, backgroundKey{}, b)
}

// BackgroundOf returns the mark ctx carries, and nil when a person is waiting
// for the command.
func BackgroundOf(ctx context.Context) *Background {
	b, _ := ctx.Value(backgroundKey{}).(*Background)

	return b
}

// Promote says a person is now waiting for the command. It is safe to call on
// nil and more than once.
func (b *Background) Promote() {
	if b == nil {
		return
	}

	b.once.Do(func() { close(b.promoted) })
}

// Promoted closes when Promote is first called. On nil it is nil, which a
// select never picks.
func (b *Background) Promoted() <-chan struct{} {
	if b == nil {
		return nil
	}

	return b.promoted
}

// Started is closed by a driver when the printer has taken a command that goes
// on running for minutes, such as a filament load. The host may answer its
// caller then and wait for the outcome on its own. A driver that answers every
// command at once never closes it.
type Started struct {
	started chan struct{}
	once    sync.Once
}

// NewStarted returns a mark that has not been closed.
func NewStarted() *Started {
	return &Started{started: make(chan struct{})}
}

type startedKey struct{}

// WithStarted returns ctx carrying s, which a driver reads with StartedOf.
func WithStarted(ctx context.Context, s *Started) context.Context {
	return context.WithValue(ctx, startedKey{}, s)
}

// StartedOf returns the mark ctx carries, and nil when nobody asked.
func StartedOf(ctx context.Context) *Started {
	s, _ := ctx.Value(startedKey{}).(*Started)

	return s
}

// Start says the printer has taken the command. It is safe to call on nil and
// more than once.
func (s *Started) Start() {
	if s == nil {
		return
	}

	s.once.Do(func() { close(s.started) })
}

// Done closes when Start is first called. On nil it is nil, which a select
// never picks.
func (s *Started) Done() <-chan struct{} {
	if s == nil {
		return nil
	}

	return s.started
}
