package xbuddy

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/internal/kernel/lane"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// The ways a filament load ends other than FINISHED. Each one answers its
// caller and frees the queue, and only the ACCEPTED before it closes the
// host's started mark.

// loading sends a load to an idle printer, waits for its frame and answers it
// ACCEPTED, and checks that only the ACCEPTED closed the host's started mark.
// It hands back the frame id and the channel the outcome arrives on.
func loading(ctx context.Context, t *testing.T, printer *hostile, frames chan []byte) (
	id uint32, answered chan outcome,
) {
	t.Helper()

	// The first state a session hears costs a SEND_STATE_INFO, which is
	// answered before the load goes, so the next frame is the load's.
	printer.text(t, `{"state":"IDLE","temp_nozzle":215}`)
	printer.text(t, fmt.Sprintf(`{"event":"STATE_CHANGED","command_id":%d,"state":"IDLE"}`, takeID(t, frames)))

	started := lane.NewStarted()
	answered = make(chan outcome, 1)

	go func() {
		result, err := printer.session.Do(lane.WithStarted(ctx, started), connectorapi.Command{
			Verb: VerbLoadFilament, Args: map[string]string{"filament": "PETG"},
		})
		answered <- outcome{result: result, err: err}
	}()

	id = takeID(t, frames)

	select {
	case <-started.Done():
		t.Fatal("the started mark closed before the printer took the load")
	default:
	}

	printer.event(t, "ACCEPTED", id)

	select {
	case <-started.Done():
	case <-time.After(hostileBudget):
		t.Fatal("the printer took the load and the started mark stayed open")
	}

	select {
	case got := <-answered:
		t.Fatalf("the load was answered on ACCEPTED with %+v and %v", got.result, got.err)
	case <-time.After(quietWindow):
	}

	return id, answered
}

func TestALoadThePrinterFailsAfterTakingItAnswersTheFailure(t *testing.T) {
	t.Parallel()

	printer := standHostile(t)
	frames := readFrames(t, printer.client)

	ctx, cancel := context.WithTimeout(t.Context(), hostileBudget)
	defer cancel()

	id, answered := loading(ctx, t, printer, frames)
	printer.event(t, "FAILED", id)

	if _, err := printer.await(t, answered); err == nil {
		t.Fatal("a load the printer reported FAILED was answered as carried out")
	}

	next := printer.start(t)
	printer.event(t, "FINISHED", takeID(t, frames))

	if _, err := printer.await(t, next); err != nil {
		t.Fatalf("the command after a failed load: %v", err)
	}
}

func TestALoadThePrinterRejectsAfterTakingItIsARefusal(t *testing.T) {
	t.Parallel()

	printer := standHostile(t)
	frames := readFrames(t, printer.client)

	ctx, cancel := context.WithTimeout(t.Context(), hostileBudget)
	defer cancel()

	id, answered := loading(ctx, t, printer, frames)
	printer.rejectFrame(t, id)

	result, err := printer.await(t, answered)
	if err != nil || result.OK {
		t.Fatalf("a load the printer rejected answered ok=%v err=%v, want a refusal", result.OK, err)
	}
}

// A caller that gives up on a running load is answered at once. The printer
// goes on loading and refuses everything meanwhile, so the next command still
// waits for the FINISHED.
func TestACallerThatGivesUpOnALoadStillLeavesTheQueueHeld(t *testing.T) {
	t.Parallel()

	printer := standHostile(t)
	frames := readFrames(t, printer.client)

	ctx, cancel := context.WithCancel(t.Context())
	id, answered := loading(ctx, t, printer, frames)

	cancel()

	if _, err := printer.await(t, answered); !errors.Is(err, context.Canceled) {
		t.Fatalf("the load whose caller left returned %v, want context.Canceled", err)
	}

	next := printer.start(t)
	expectNoFrame(t, frames, "while the printer was still loading")

	printer.event(t, "FINISHED", id)
	printer.event(t, "FINISHED", takeID(t, frames))

	if _, err := printer.await(t, next); err != nil {
		t.Fatalf("the command after the load: %v", err)
	}
}

// A connection that ends during a load cannot carry its FINISHED, and the
// printer may have loaded or not, so the load is unanswered and not waited for
// until the filament deadline.
func TestALoadWhoseConnectionEndsIsUnanswered(t *testing.T) {
	t.Parallel()

	printer := standHostile(t)
	frames := readFrames(t, printer.client)

	ctx, cancel := context.WithTimeout(t.Context(), hostileBudget)
	defer cancel()

	_, answered := loading(ctx, t, printer, frames)

	if err := printer.client.Close(); err != nil {
		t.Fatalf("drop the connection: %v", err)
	}

	if _, err := printer.await(t, answered); !fault.HasCode(err, connectorapi.CommandUnanswered.Code()) {
		t.Fatalf("a load whose connection ended returned %v, want %s", err, connectorapi.CommandUnanswered.Code())
	}
}
