package echo

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// Session is one connected device.
//
// The host calls Do on one goroutine while the device calls the routes on
// others. Everything between them goes through a channel. The waiting map, the
// file tree and the upload in flight are read and written only under mu, and
// nothing blocks while it has mu.
type Session struct {
	identity connectorapi.Identity
	caps     connectorapi.Set
	// probe is what the device claimed in its handshake, nil when it claimed
	// nothing.
	probe connectorapi.Set
	// idle bounds a stalled transfer, as Driver.streamIdle says.
	idle time.Duration

	// queued passes a command from Do to the next poll. It is bounded, so a
	// device that stops polling fails commands.
	queued chan *call

	// patches is what the host reads. pump is its only writer and its only
	// closer, so Close cannot race a send.
	inbox   chan connectorapi.StatePatch
	patches chan connectorapi.StatePatch

	done      chan struct{}
	closeOnce sync.Once
	// onClose drops the driver's reference to this session. It is set at
	// construction, before another goroutine can reach the session.
	onClose func()

	nextID atomic.Uint64

	mu      sync.Mutex
	waiting map[uint64]*call
	// tree is the file tree the device last reported, nil until it reports
	// one.
	tree []heldStorage
	// upload is the transfer in flight, nil when none is. A device takes one
	// file at a time.
	upload *upload
}

// outcome is the device's answer to one command.
type outcome struct {
	result connectorapi.Result
	// reason is the device's sentence for a person, beside the machine reason.
	reason string
}

// call is one command waiting for the device to answer it.
type call struct {
	id  uint64
	cmd connectorapi.Command
	// result gets one outcome. It is buffered, so delivering it never blocks
	// on a caller that gave up.
	result chan outcome
	// once guards result against a device that answers the same id twice.
	once sync.Once
}

const (
	// patchBacklog is how many state patches may wait for the host to read
	// them.
	patchBacklog = 32
)

func newSession(
	identity connectorapi.Identity, caps, probe connectorapi.Set, queueDepth int, idle time.Duration,
	onClose func(),
) *Session {
	s := &Session{
		identity: identity,
		caps:     caps,
		probe:    probe,
		idle:     idle,
		onClose:  onClose,
		queued:   make(chan *call, queueDepth),
		inbox:    make(chan connectorapi.StatePatch, patchBacklog),
		patches:  make(chan connectorapi.StatePatch),
		done:     make(chan struct{}),
		waiting:  make(map[uint64]*call),
	}

	go s.pump()

	return s
}

// Identity is what the device said it is when it dialled in.
func (s *Session) Identity() connectorapi.Identity { return s.identity }

// Capabilities is the resolved set and its epoch. The set is a copy, so a
// caller cannot change it within an epoch. The epoch is always 1: this dialect
// does not renegotiate. A dialect that does raises the epoch and swaps the set
// atomically.
func (s *Session) Capabilities() (connectorapi.Set, uint64) { return s.caps.Clone(), 1 }

// Probe is what the device claimed in its handshake, or nil when it claimed
// nothing. The host narrows the printer's capabilities to it.
func (s *Session) Probe() connectorapi.Set { return s.probe.Clone() }

// State is the channel of updates to the state tree. It closes when the
// session does.
func (s *Session) State() <-chan connectorapi.StatePatch { return s.patches }

// Do sends one command to the device and waits for its answer. The host has
// already validated the arguments against Capabilities.
func (s *Session) Do(ctx context.Context, cmd connectorapi.Command) (connectorapi.Result, error) {
	answer, err := s.ask(ctx, cmd)

	return answer.result, err
}

// ask is Do with the device's sentence for a person kept beside the result.
func (s *Session) ask(ctx context.Context, cmd connectorapi.Command) (outcome, error) {
	pending, err := s.place(ctx, cmd)
	if err != nil {
		return outcome{}, err
	}

	select {
	case answer := <-pending.result:
		return answer, nil
	case <-ctx.Done():
		s.abandon(pending.id)

		return outcome{}, fmt.Errorf("echo: waiting for %s: %w", cmd.Verb, ctx.Err())
	case <-s.done:
		s.abandon(pending.id)

		return outcome{}, fmt.Errorf("echo: %s: %w", cmd.Verb, ErrSessionClosed)
	}
}

// place queues one command for the device and returns the call its answer
// arrives on.
func (s *Session) place(ctx context.Context, cmd connectorapi.Command) (*call, error) {
	// The host already refused a verb this printer does not have. This is a
	// second check, so a device never answers for an undeclared verb.
	if !s.caps.Has(cmd.Verb) {
		return nil, connectorapi.CapabilityNotSupported.
			New("the printer does not have that capability").
			With(fault.StringParam("verb", cmd.Verb.String()))
	}

	pending := &call{
		id:     s.nextID.Add(1),
		cmd:    cmd,
		result: make(chan outcome, 1),
	}

	if err := s.offer(ctx, pending); err != nil {
		return nil, err
	}

	return pending, nil
}

// offer puts a command in the queue. It fails at once when the queue is full,
// so a caller does not wait behind a stalled device.
func (s *Session) offer(ctx context.Context, pending *call) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("echo: %s: %w", pending.cmd.Verb, err)
	}

	select {
	case <-s.done:
		return fmt.Errorf("echo: %s: %w", pending.cmd.Verb, ErrSessionClosed)
	default:
	}

	s.mu.Lock()
	s.waiting[pending.id] = pending
	s.mu.Unlock()

	select {
	case s.queued <- pending:
		return nil
	default:
		s.abandon(pending.id)

		// Return the registered code, with the sentinel as the cause. The
		// host reports an unregistered error as an internal one.
		return connectorapi.CommandQueueFull.
			New("the device is not draining its command queue").
			With(fault.StringParam("verb", pending.cmd.Verb.String())).
			Wrap(ErrQueueFull)
	}
}

// nextCall answers one poll. ok is false when the window passed with nothing
// queued.
func (s *Session) nextCall(ctx context.Context, window time.Duration) (*call, bool) {
	timer := time.NewTimer(window)
	defer timer.Stop()

	select {
	case pending := <-s.queued:
		return pending, true
	case <-timer.C:
		return nil, false
	case <-ctx.Done():
		return nil, false
	case <-s.done:
		return nil, false
	}
}

// complete gives one outcome to the caller waiting for it. An unknown id is
// dropped.
func (s *Session) complete(id uint64, answer outcome) {
	s.mu.Lock()
	pending, ok := s.waiting[id]
	delete(s.waiting, id)
	s.mu.Unlock()

	if !ok {
		return
	}

	pending.once.Do(func() { pending.result <- answer })
}

// abandon forgets a command whose caller has stopped waiting.
func (s *Session) abandon(id uint64) {
	s.mu.Lock()
	delete(s.waiting, id)
	s.mu.Unlock()
}

// report queues one state patch for the host.
func (s *Session) report(ctx context.Context, patch connectorapi.StatePatch) error {
	select {
	case s.inbox <- patch:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("echo: reporting %s: %w", patch.Path, ctx.Err())
	case <-s.done:
		return fmt.Errorf("echo: reporting %s: %w", patch.Path, ErrSessionClosed)
	}
}

// pump is the only writer to patches and the only one that closes it, so a
// handler never sends on a closed channel.
func (s *Session) pump() {
	defer close(s.patches)

	for {
		select {
		case <-s.done:
			return
		case patch := <-s.inbox:
			select {
			case s.patches <- patch:
			case <-s.done:
				return
			}
		}
	}
}

// Close releases the session. It is safe to call more than once.
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		close(s.done)

		if s.onClose != nil {
			s.onClose()
		}
	})

	return nil
}
