package main

import (
	"testing"
	"time"
)

func TestJobFrames(t *testing.T) {
	t.Parallel()

	cases := []struct {
		printFor, cadence time.Duration
		want              int
	}{
		{5 * time.Minute, time.Second, 300},
		{0, time.Second, 0},
		{time.Minute, 0, 0},
		{time.Millisecond, time.Second, 1},
	}

	for _, c := range cases {
		if got := jobFrames(c.printFor, c.cadence); got != c.want {
			t.Errorf("jobFrames(%v, %v) = %d, want %d", c.printFor, c.cadence, got, c.want)
		}
	}
}

// -tagged needs a model with an NFC reader, and gives each printer its own
// spool.
func TestBuildTagged(t *testing.T) {
	t.Parallel()

	opts := options{url: "http://127.0.0.1:1", model: "COREONE", serial: "SIM", count: 2, tagged: true}

	printers, err := build(opts, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	first, _ := printers[0].Spool("0")
	second, _ := printers[1].Spool("0")

	if first.Tag == nil || second.Tag == nil || first.Tag.InstanceUUID == second.Tag.InstanceUUID {
		t.Errorf("the printers hold %+v and %+v, want two tagged spools", first.Tag, second.Tag)
	}

	opts.model = "MK4"
	if _, err = build(opts, nil); err == nil {
		t.Error("an MK4 took a tagged spool")
	}
}
