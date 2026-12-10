package profile_test

import (
	"testing"

	"github.com/prusa3d/prusa-connect/internal/printer/profile"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

// Only a driver declares that it reads a file once. The host mints the key for
// no model, so a profile never keeps it for a driver that did not declare it.
func TestTheHostMintsNoSequentialUpload(t *testing.T) {
	t.Parallel()

	for _, doc := range profile.ModelDocs() {
		if profile.HostMinted(doc.Model).Has(connectorapi.VerbFileUploadSequential) {
			t.Errorf("%s: the host mints %s", doc.Model, connectorapi.VerbFileUploadSequential)
		}
	}

	if len(profile.ModelDocs()) == 0 {
		t.Fatal("no model was checked")
	}
}
