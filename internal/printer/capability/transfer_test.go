package capability_test

import (
	"testing"

	"github.com/prusa3d/prusa-connect/internal/printer/capability"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// A file that opens once reaches only a driver whose printer carries both
// keys: the sequential promise and the upload it is a kind of.
func TestASequentialSendTakesBothKeys(t *testing.T) {
	t.Parallel()

	for name, set := range map[string]capability.Resolution{
		"no key":          resolutionOf(connectorapi.VerbSendFileInfo),
		"upload only":     resolutionOf(connectorapi.VerbFileUpload),
		"sequential only": resolutionOf(connectorapi.VerbFileUploadSequential),
	} {
		driver := &acceptingSession{}
		session := capability.Wrap(driver, set)

		err := session.SendSequential(t.Context(), connectorapi.Upload{Path: "usb/part.gcode"})
		if !fault.HasCode(err, connectorapi.CapabilityNotSupported.Code()) {
			t.Errorf("%s: answered %v, want CAPABILITY_NOT_SUPPORTED", name, err)
		}

		if driver.calls != 0 {
			t.Errorf("%s: %d calls reached the driver, want none", name, driver.calls)
		}
	}

	driver := &acceptingSession{}
	session := capability.Wrap(driver,
		resolutionOf(connectorapi.VerbFileUpload, connectorapi.VerbFileUploadSequential))

	if err := session.SendSequential(t.Context(), connectorapi.Upload{Path: "usb/part.gcode"}); err != nil {
		t.Fatalf("a printer with both keys was refused: %v", err)
	}

	if driver.calls != 1 {
		t.Errorf("%d calls reached the driver, want one", driver.calls)
	}
}
