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
