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

// A load names the slot only on a model that drives an MMU; a tool changer
// names the head instead.
func TestOnlyAnMMUModelsLoadNamesASlot(t *testing.T) {
	t.Parallel()

	slot := connectorapi.ArgumentKey("core.command.load_filament", "slot")

	for model, want := range map[string]bool{"MK4S": true, "CoreOne": true, "XL": false, "MINI": false} {
		if got := profile.HostMinted(model).Has(slot); got != want {
			t.Errorf("%s: the load names a slot = %v, want %v", model, got, want)
		}
	}
}
