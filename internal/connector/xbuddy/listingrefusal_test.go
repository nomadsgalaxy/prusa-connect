package xbuddy

import (
	"errors"
	"fmt"
	"testing"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// The firmware refuses SEND_FILE_INFO for a path that names nothing with the
// reason "File not found" and no machine reason (src/connect/render.cpp). Only
// that refusal says the path holds nothing. Every other refusal is the
// printer's own, such as a printer in its error state.
func TestARefusedListingSaysWhenThePathHoldsNothing(t *testing.T) {
	t.Parallel()

	cases := []struct {
		reason  string
		nothing bool
	}{
		{"File not found", true},
		{"Won't accept commands in error state", false},
		{"Forbidden path", false},
	}

	for _, one := range cases {
		t.Run(one.reason, func(t *testing.T) {
			t.Parallel()

			printer := standHostile(t)
			listed := printer.list(t, "/usb/gone.bgcode")
			id := printer.takeFrame(t)

			printer.text(t, fmt.Sprintf(`{"event":"REJECTED","command_id":%d,"reason":%q}`, id, one.reason))

			result := printer.awaitListing(t, listed)
			if !errors.Is(result.err, connectorapi.ErrListingRefused) {
				t.Fatalf("the refusal reads %v, want one carrying ErrListingRefused", result.err)
			}

			if got := errors.Is(result.err, connectorapi.ErrNothingAtPath); got != one.nothing {
				t.Errorf("the refusal %q carries ErrNothingAtPath: %t, want %t", one.reason, got, one.nothing)
			}
		})
	}
}
