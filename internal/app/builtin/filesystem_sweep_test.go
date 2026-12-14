package builtin_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/app/builtin"
	"github.com/prusa3d/prusa-connect/internal/extension/host"
	"github.com/prusa3d/prusa-connect/internal/extension/registry"
	"github.com/prusa3d/prusa-connect/internal/kernel/ref"
	"github.com/prusa3d/prusa-connect/sdk/storageapi"
)

// leftoverName has the shape of an upload's temporary file from an earlier run.
const leftoverName = ".a.gcode.part-ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// buildLogged constructs a filesystem storage over root and returns what the
// host logged while it was built.
func buildLogged(t *testing.T, root string) (storageapi.Provider, []slog.Record) {
	t.Helper()

	instance, err := ref.New(ref.KindStorage, "local")
	require.NoError(t, err)

	types, err := registry.New()
	require.NoError(t, err)

	capture := &recordingHandler{}
	handle := host.Discard()
	handle.Logger = slog.New(capture)

	built, err := registry.Construct[storageapi.Provider](
		t.Context(),
		types,
		ref.KindStorage,
		handle,
		registry.Spec{Ref: instance, Type: builtin.TypeFilesystem, Config: []byte(`{"root":"` + slash(root) + `"}`)},
	)
	require.NoError(t, err)

	return built, capture.records
}

// recordingHandler keeps every record it is given.
type recordingHandler struct {
	records []slog.Record
}

func (*recordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingHandler) Handle(_ context.Context, r slog.Record) error {
	h.records = append(h.records, r)

	return nil
}

func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

func attrs(r slog.Record) map[string]any {
	out := map[string]any{}

	r.Attrs(func(a slog.Attr) bool {
		out[a.Key] = a.Value.Any()

		return true
	})

	return out
}

func TestBuildingTheStorageRemovesAndReportsLeftovers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	leftover := filepath.Join(root, leftoverName)
	require.NoError(t, os.WriteFile(leftover, []byte("partial"), 0o600))

	_, records := buildLogged(t, root)

	require.NoFileExists(t, leftover)

	var found []map[string]any

	for _, r := range records {
		if r.Message == "upload leftovers removed" {
			require.Equal(t, slog.LevelInfo, r.Level)

			found = append(found, attrs(r))
		}
	}

	require.Len(t, found, 1)
	require.EqualValues(t, 1, found[0]["removed"])
}

func TestBuildingTheStorageLogsASweepThatFailsAndStillBuilds(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop this user")
	}

	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	require.NoError(t, os.Mkdir(locked, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(locked, leftoverName), []byte("partial"), 0o600))
	require.NoError(t, os.Chmod(locked, 0o500))

	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	built, records := buildLogged(t, root)
	require.NotNil(t, built)

	var warned []slog.Record

	for _, r := range records {
		if r.Level == slog.LevelWarn {
			warned = append(warned, r)
		}
	}

	require.Len(t, warned, 1)
	require.Contains(t, attrs(warned[0])["error"].(error).Error(), leftoverName)
}
