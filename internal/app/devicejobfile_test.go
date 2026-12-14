package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/platform/devicestore"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/fault"
)

// The two files of a USB stick swapped in after a print. The firmware gives
// each file of a FAT stick a short file name (for example `SPACER~1.BGC`) in
// the order the files were written, so the short file name the print was
// reported under now belongs to an older file that starts with the same
// letters, and the copy of the printed file has another one.
const (
	swapPrinted      = "spacer test v2_0.4n_0.1mm_PETG,PETG,PLA_XLIS_14h59m.bgcode"
	swapPrintedShort = "SPACER~5.BGC"
	swapOther        = "spacer test_0.4n_0.1mm_PETG,PETG,PLA_XLIS_11h18m.bgcode"
)

// swapSession is a printer holding the swapped-in stick. Its listing has the
// shape the xbuddy driver gives a firmware listing: each entry is addressed by
// its long name and carries the short name beside it. Like the firmware, it
// answers about a file asked for by either name, and it keeps the path of the
// last print it was told to start.
type swapSession struct {
	countedSession

	files []connectorapi.File

	mu      sync.Mutex
	started string
	asked   int
	// refusal is the reason the printer refuses every question about a file
	// with, such as a printer in its error state. Empty answers as usual.
	refusal string
}

func newSwapSession(t *testing.T, serial string, files []connectorapi.File) *swapSession {
	t.Helper()

	return &swapSession{
		identity: connectorapi.Identity{Vendor: "Prusa", Model: "XL", Serial: serial},
		patches:  make(chan connectorapi.StatePatch),
		files:    files,
	}
}

func (*swapSession) Storages(context.Context) ([]connectorapi.Storage, error) {
	return []connectorapi.Storage{{Mountpoint: "/usb", Name: "usb"}}, nil
}

func (s *swapSession) List(_ context.Context, asked string) (connectorapi.Listing, error) {
	asked = strings.TrimPrefix(asked, "/")
	if asked == "usb" {
		entries := make([]connectorapi.File, 0, len(s.files))
		for _, file := range s.files {
			file.Preview = nil
			entries = append(entries, file)
		}

		return connectorapi.Listing{Directory: connectorapi.File{Path: "usb", Folder: true}, Entries: entries}, nil
	}

	s.mu.Lock()
	s.asked++
	refusal := s.refusal
	s.mu.Unlock()

	if refusal != "" {
		return connectorapi.Listing{}, driverRefusal(asked, refusal)
	}

	for _, file := range s.files {
		if file.Path == asked || strings.EqualFold(file.Name, path.Base(asked)) {
			return connectorapi.Listing{Directory: file}, nil
		}
	}

	return connectorapi.Listing{}, driverRefusal(asked, "File not found")
}

// driverRefusal is the error the xbuddy driver returns when the firmware
// refuses SEND_FILE_INFO. The firmware sends its reason with no machine
// reason, and the driver carries the reason as both. A path that names
// nothing carries ErrNothingAtPath too.
func driverRefusal(asked string, reason string) error {
	cause := connectorapi.ErrListingRefused
	if reason == "File not found" {
		cause = errors.Join(cause, connectorapi.ErrNothingAtPath)
	}

	return connectorapi.ListingRefused.
		New(reason).
		With(
			fault.StringParam("path", asked),
			fault.StringParam("machine_reason", reason),
			fault.StringParam("reason", reason),
		).
		Wrap(cause)
}

func (s *swapSession) Do(_ context.Context, cmd connectorapi.Command) (connectorapi.Result, error) {
	if cmd.Verb == connectorapi.Capability(httpapi.StartPrintVerb) {
		s.mu.Lock()
		s.started = cmd.Args[httpapi.StartPrintPathArgument]
		s.mu.Unlock()
	}

	return connectorapi.Result{OK: true}, nil
}

// askedAbout is how many times the printer was asked about one file.
func (s *swapSession) askedAbout() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.asked
}

func (s *swapSession) startedPath() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.started
}

// swapPicture is a picture of one colour, so two files' pictures differ.
func swapPicture(t *testing.T, shade uint8) []byte {
	t.Helper()

	picture := image.NewGray(image.Rect(0, 0, 16, 16))
	for x := range 16 {
		for y := range 16 {
			picture.SetGray(x, y, color.Gray{Y: shade})
		}
	}

	var encoded bytes.Buffer
	require.NoError(t, png.Encode(&encoded, picture))

	return encoded.Bytes()
}

// swapPrintedSize is the printed file's length, as JOB_INFO reported it.
const swapPrintedSize = 222

// swapTree is the state tree after the print ended, as the xbuddy driver
// reports it: the path ends in the long name JOB_INFO showed, in the folder
// it reported, and the length JOB_INFO gave stands beside it. The driver's own
// tests hold that rule. The tests in this file take the long path as given and
// check that the core carries it unchanged to the jobs routes, the device
// listing, the picture and the print start.
func swapTree() map[string]json.RawMessage {
	return swapTreeSized(`222`)
}

// swapTreeSized is swapTree with another /job/size, or none for "".
func swapTreeSized(size string) map[string]json.RawMessage {
	tree := map[string]string{
		"/state": `"IDLE"`, "/job/id": `41`, "/job/state": `"FINISHED"`,
		"/job/path": `"/usb/` + swapPrinted + `"`, "/job/display": `"` + swapPrinted + `"`,
	}
	if size != "" {
		tree["/job/size"] = size
	}

	return treeOf(tree)
}

// swapJob is the print as the jobs routes serve its stored row.
func swapJob(t *testing.T) httpapi.DeviceJob {
	t.Helper()

	return swapJobOf(t, swapTree())
}

// swapJobOf is the print one tree stands for, as the jobs routes serve it.
func swapJobOf(t *testing.T, tree map[string]json.RawMessage) httpapi.DeviceJob {
	t.Helper()

	record := devicestore.DeviceRecord{DeviceID: "p-alpha", LastSeen: startedAtInApp, State: tree}
	row, held := jobRowOf(record, jobFactsOf(tree), "print-1")
	require.True(t, held)

	return jobRender(row)
}

// A print is named by the driver's path in the stored row and in the device
// listing's summary alike.
func TestAPrintIsNamedByOnePathEverywhere(t *testing.T) {
	t.Parallel()

	want := "/usb/" + swapPrinted

	require.Equal(t, want, swapJob(t).Path)
	require.Equal(t, int64(swapPrintedSize), swapJob(t).Size)

	summary := jobOf(swapTree(), newPrintBook(), "p-alpha")
	require.NotNil(t, summary)
	require.Equal(t, want, summary.Path)
}

// After a stick swap the print's short name names another file. The print's
// picture is still its own file's, and Print again starts its own file.
func TestAPrintAfterAStickSwapKeepsItsOwnFile(t *testing.T) {
	t.Parallel()

	own := swapPicture(t, 0xf0)
	files := []connectorapi.File{
		{
			Path: "usb/" + swapOther, Name: "SPACER~1.BGC", DisplayName: swapOther,
			Size: 111, Modified: 1_690_000_000, Preview: swapPicture(t, 0x10),
		},
		{
			Path: "usb/" + swapPrinted, Name: swapPrintedShort, DisplayName: swapPrinted,
			Size: 222, Modified: 1_700_000_000, Preview: own,
		},
	}

	for _, held := range []bool{true, false} {
		name := "with no listing held"
		if held {
			name = "with the folder's listing held"
		}

		t.Run(name, func(t *testing.T) {
			t.Parallel()

			session := newSwapSession(t, "SIM-SWAP-"+strings.ReplaceAll(name, " ", "-"), files)
			plane, id, owner := arriveCounted(t, session, &session.countedSession, "IDLE")
			plane.listings = newListingCache(1 << 20)

			if held {
				_, err := plane.Files(t.Context(), owner, id, "usb", false)
				require.NoError(t, err)
			}

			job := swapJob(t)

			picture, err := plane.Thumbnail(t.Context(), owner, id, job.Path, job.Size, 0)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(own, picture.Bytes), "the print shows another file's picture")

			_, err = plane.Print(t.Context(), owner, id, httpapi.DevicePrint{Path: job.Path, Size: job.Size})
			require.NoError(t, err)
			assert.Equal(t, "/usb/"+swapPrinted, session.startedPath(), "Print again started another file")
		})
	}
}

// After a stick swap that took the print's file away, the print shows no
// picture rather than the picture of the file that now has its short name.
func TestAPrintWhoseFileIsGoneShowsNoPicture(t *testing.T) {
	t.Parallel()

	files := []connectorapi.File{{
		Path: "usb/" + swapOther, Name: "SPACER~1.BGC", DisplayName: swapOther,
		Size: 111, Modified: 1_690_000_000, Preview: swapPicture(t, 0x10),
	}}

	session := newSwapSession(t, "SIM-SWAP-GONE", files)
	plane, id, owner := arriveCounted(t, session, &session.countedSession, "IDLE")
	plane.listings = newListingCache(1 << 20)

	_, err := plane.Files(t.Context(), owner, id, "usb", false)
	require.NoError(t, err)

	_, err = plane.Thumbnail(t.Context(), owner, id, swapJob(t).Path, 0, 0)
	require.Error(t, err, "the print shows the picture of the file that took its short name")
}

// swapResliced is the stick after the print's file was sliced again under the
// same long name. The file at the print's path is another file now, and only
// its length tells it apart.
func swapResliced(t *testing.T) []connectorapi.File {
	t.Helper()

	return []connectorapi.File{{
		Path: "usb/" + swapPrinted, Name: swapPrintedShort, DisplayName: swapPrinted,
		Size: 333, Modified: 1_710_000_000, Preview: swapPicture(t, 0x80),
	}}
}

// swapPlane is a printer holding files, with the folder's listing held or not.
func swapPlane(
	t *testing.T,
	serial string,
	files []connectorapi.File,
	held bool,
) (*devices, string, string, *swapSession) {
	t.Helper()

	session := newSwapSession(t, serial, files)
	plane, id, owner := arriveCounted(t, session, &session.countedSession, "IDLE")
	plane.listings = newListingCache(1 << 20)
	// No walk asks about the files, so every question is the call's own.
	plane.prefetchThumbnails = false

	if held {
		_, err := plane.Files(t.Context(), owner, id, "usb", false)
		require.NoError(t, err)
	}

	return plane, id, owner, session
}

// A file of the print's name and another size is not the print's file. The
// print shows no picture and Print again starts nothing.
func TestAPrintWhoseFileHasAnotherSizeIsNotItsFile(t *testing.T) {
	t.Parallel()

	for _, held := range []bool{true, false} {
		t.Run(
			map[bool]string{true: "with the folder's listing held", false: "with no listing held"}[held],
			func(t *testing.T) {
				t.Parallel()

				plane, id, owner, session := swapPlane(
					t,
					"SIM-RESLICED-"+map[bool]string{true: "HELD", false: "ASKED"}[held],
					swapResliced(t),
					held,
				)
				job := swapJob(t)

				_, err := plane.Thumbnail(t.Context(), owner, id, job.Path, job.Size, 0)
				require.Error(t, err, "the print shows the picture of a file of another size")

				_, err = plane.Print(t.Context(), owner, id, httpapi.DevicePrint{Path: job.Path, Size: job.Size})
				require.Truef(t, fault.HasCode(err, fault.StorageFileNotFound.Code()),
					"Print again of a file of another size answered %v", err)
				assert.Empty(t, session.startedPath(), "Print again started a file of another size")

				if held {
					assert.Zero(t, session.askedAbout(), "the printer was asked about a file its held listing names")
				}
			},
		)
	}
}

// Print again does not wait for the pictures a page is loading. The printer
// answers one picture question at a time, and the question about the print's
// file is not one of them.
func TestAPrintDoesNotWaitForPictures(t *testing.T) {
	t.Parallel()

	files := []connectorapi.File{{
		Path: "usb/" + swapPrinted, Name: swapPrintedShort, DisplayName: swapPrinted,
		Size: swapPrintedSize, Modified: 1_700_000_000, Preview: swapPicture(t, 0xf0),
	}}

	plane, id, owner, session := swapPlane(t, "SIM-PICTURES-BUSY", files, false)

	entry, ok := plane.entry(id)
	require.True(t, ok)

	// A picture question is open and holds the slot for the whole call.
	entry.pictures <- struct{}{}
	defer func() { <-entry.pictures }()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	job := swapJob(t)
	_, err := plane.Print(ctx, owner, id, httpapi.DevicePrint{Path: job.Path, Size: job.Size})
	require.NoError(t, err, "Print again waited for the picture questions")
	assert.Equal(t, "/usb/"+swapPrinted, session.startedPath())
}

// A path that names a folder holds no file of the print's size, and Print
// again starts nothing.
func TestAPrintOfAFolderIsNotFound(t *testing.T) {
	t.Parallel()

	files := []connectorapi.File{{Path: "usb/prints", Name: "PRINTS", DisplayName: "prints", Folder: true}}

	plane, id, owner, session := swapPlane(t, "SIM-FOLDER-ASKED", files, false)

	_, err := plane.Print(t.Context(), owner, id, httpapi.DevicePrint{Path: "/usb/prints", Size: swapPrintedSize})
	require.Truef(t, fault.HasCode(err, fault.StorageFileNotFound.Code()), "Print again of a folder answered %v", err)
	assert.Empty(t, session.startedPath(), "Print again started a folder")
}

// A print whose file is gone, asked about with no listing held, is refused as a
// file not found, which is the printer's own refusal to report the path.
func TestAPrintOfAFileThatIsGoneIsNotFound(t *testing.T) {
	t.Parallel()

	files := []connectorapi.File{{
		Path: "usb/" + swapOther, Name: "SPACER~1.BGC", DisplayName: swapOther,
		Size: 111, Modified: 1_690_000_000, Preview: swapPicture(t, 0x10),
	}}

	plane, id, owner, session := swapPlane(t, "SIM-GONE-ASKED", files, false)
	job := swapJob(t)

	_, err := plane.Print(t.Context(), owner, id, httpapi.DevicePrint{Path: job.Path, Size: job.Size})
	require.Truef(t, fault.HasCode(err, fault.StorageFileNotFound.Code()),
		"Print again of a file that is gone answered %v", err)
	assert.Empty(t, session.startedPath(), "Print again started a file that is gone")
}

// Only the refusal that says the path names no file is a file not found. Every
// other refusal reaches the caller with the printer's own reason,
// and nothing is started.
func TestAPrintKeepsThePrintersOtherRefusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		reason   string
		notFound bool
	}{
		{"File not found", true},
		{"Forbidden path", false},
		{"Won't accept commands in error state", false},
		{"Processing other command", false},
	}

	for _, one := range cases {
		t.Run(one.reason, func(t *testing.T) {
			t.Parallel()

			plane, id, owner, session := swapPlane(t, "SIM-REFUSED-"+strings.ReplaceAll(one.reason, " ", "-"),
				swapResliced(t), false)
			session.mu.Lock()
			session.refusal = one.reason
			session.mu.Unlock()

			job := swapJob(t)
			_, err := plane.Print(t.Context(), owner, id, httpapi.DevicePrint{Path: job.Path, Size: job.Size})
			assert.Empty(t, session.startedPath(), "a refused question started the print")

			if one.notFound {
				require.Truef(t, fault.HasCode(err, fault.StorageFileNotFound.Code()), "the print answered %v", err)

				return
			}

			require.Truef(t, fault.HasCode(err, connectorapi.ListingRefused.Code()), "the print answered %v", err)

			refused, ok := errors.AsType[*fault.Fault](err)
			require.True(t, ok)

			reason, ok := refused.Params().Get("machine_reason")
			require.True(t, ok)
			assert.Equal(t, one.reason, reason.String(), "the printer's reason was lost")
		})
	}
}

// A print recorded with no size, from a row written before the size was kept
// or a machine that reports none, reaches the file at its path as before.
func TestAPrintWithNoSizeReachesTheFileAtItsPath(t *testing.T) {
	t.Parallel()

	job := swapJobOf(t, swapTreeSized(""))
	require.Zero(t, job.Size)

	plane, id, owner, session := swapPlane(t, "SIM-UNSIZED", swapResliced(t), true)

	picture, err := plane.Thumbnail(t.Context(), owner, id, job.Path, job.Size, 0)
	require.NoError(t, err)
	assert.NotEmpty(t, picture.Bytes)

	_, err = plane.Print(t.Context(), owner, id, httpapi.DevicePrint{Path: job.Path, Size: job.Size})
	require.NoError(t, err)
	assert.Equal(t, "/usb/"+swapPrinted, session.startedPath())
}
