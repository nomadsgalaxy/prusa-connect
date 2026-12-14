package connectorapitest_test

import (
	"errors"
	"io"
	"testing"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi/connectorapitest"
)

func TestASequentialContentOpensOnceFromItsStart(t *testing.T) {
	t.Parallel()

	content := connectorapitest.NewSequentialContent([]byte("0123456789"))

	r, err := content.Open(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}

	got, err := io.ReadAll(r)
	if err != nil || string(got) != "0123456789" {
		t.Fatalf("read %q, %v", got, err)
	}

	if _, err = content.Open(t.Context(), 0); !errors.Is(err, connectorapi.ErrContentSequential) {
		t.Fatalf("a second open answered %v", err)
	}

	if content.Opens() != 2 {
		t.Fatalf("counted %d opens", content.Opens())
	}
}

func TestASequentialContentRefusesAnOffset(t *testing.T) {
	t.Parallel()

	content := connectorapitest.NewSequentialContent([]byte("0123456789"))

	if _, err := content.Open(t.Context(), 3); !errors.Is(err, connectorapi.ErrContentSequential) {
		t.Fatalf("an open at offset 3 answered %v", err)
	}
}

func TestAFailingSequentialContentFailsAfterItsFirstBytes(t *testing.T) {
	t.Parallel()

	broken := errors.New("the client went away")
	content := connectorapitest.NewFailingSequentialContent([]byte("0123456789"), 4, broken)

	if content.Size() != 10 {
		t.Fatalf("the size is %d, not the whole of the data", content.Size())
	}

	r, err := content.Open(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}

	got, err := io.ReadAll(r)
	if string(got) != "0123" || !errors.Is(err, broken) {
		t.Fatalf("read %q, %v", got, err)
	}

	if _, err = content.Open(t.Context(), 0); !errors.Is(err, connectorapi.ErrContentSequential) {
		t.Fatalf("a second open answered %v", err)
	}

	if content.Opens() != 2 {
		t.Fatalf("counted %d opens", content.Opens())
	}
}

func TestAFailingSequentialContentWithNoErrorStillFails(t *testing.T) {
	t.Parallel()

	content := connectorapitest.NewFailingSequentialContent([]byte("0123456789"), 4, nil)

	r, err := content.Open(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}

	got, err := io.ReadAll(r)
	if string(got) != "0123" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("read %q, %v", got, err)
	}
}

// A content that would fail only after its last byte, or that has no bytes,
// never fails for a driver that reads to the size, so it is refused. So is an
// after below zero.
func TestAFailingSequentialContentMustFailBeforeItsEnd(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		data  string
		after int
	}{
		{"at the end", "0123456789", 10},
		{"past the end", "0123456789", 20},
		{"before the start", "0123456789", -1},
		{"no data", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			defer func() {
				if recover() == nil {
					t.Fatalf("a content of %d bytes failing after %d was made", len(tc.data), tc.after)
				}
			}()

			connectorapitest.NewFailingSequentialContent([]byte(tc.data), tc.after, nil)
		})
	}
}
