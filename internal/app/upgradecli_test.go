package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/prusa3d/prusa-connect/internal/app/hostschema"
	"github.com/prusa3d/prusa-connect/internal/kernel/sqlstore"
	"github.com/prusa3d/prusa-connect/internal/upgrade"
)

func TestUpgradeCheckRehearsesTheHostOnASnapshot(t *testing.T) {
	t.Parallel()

	// The skin key is ignored rather than refused, so the rehearsal passes and
	// names it among the warnings the updater keeps.
	configPath, database := migratedHost(t, "core:\n  frontend:\n    skin: prusa\n")

	var out bytes.Buffer
	if err := Upgrade(t.Context(), &out, []string{"check", "-config", configPath, "-json"}); err != nil {
		t.Fatal(err)
	}

	var report upgrade.RehearsalReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.CheckedAt.IsZero() || report.DurationMS <= 0 {
		t.Fatalf("rehearsal report is %#v", report)
	}
	if !slices.ContainsFunc(report.Warnings, func(warning string) bool {
		return strings.Contains(warning, "line 3: core.frontend.skin")
	}) {
		t.Fatalf("rehearsal warnings %q do not name the ignored key", report.Warnings)
	}

	migratorDB, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = migratorDB.Close() }()

	var applied int
	if err = migratorDB.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM schema_migration").
		Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != 17 {
		t.Fatalf("live database has %d migrations", applied)
	}
}

// migratedHost writes a configuration file and a host database at the schema
// of this build beside it, and returns the two paths.
func migratedHost(t *testing.T, configuration string) (string, string) {
	t.Helper()

	root := t.TempDir()
	configPath := filepath.Join(root, "config", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(configuration), 0o600); err != nil {
		t.Fatal(err)
	}

	database := filepath.Join(root, "config", "config.d", "authz.db")
	if err := os.MkdirAll(filepath.Dir(database), 0o700); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", database+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	migrator, err := hostschema.Migrator(db, sqlstore.EngineSQLite, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err = migrator.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}

	return configPath, database
}

// TestUpgradeCheckLeavesTheHistoryStoreAlone declares the history store the
// first-run wizard declares. The rehearsal migrates the host database alone,
// so what the history file holds, or that it is absent, never decides it.
func TestUpgradeCheckLeavesTheHistoryStoreAlone(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		content []byte
	}{
		{name: "the file does not exist"},
		{name: "the file is no database a snapshot could copy", content: []byte("not a database")},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			history := filepath.Join(t.TempDir(), "history.db")
			if test.content != nil {
				if err := os.WriteFile(history, test.content, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			configPath, _ := migratedHost(t, "resources:\n  history:\n    past:\n      type: core/sqlite\n"+
				"      config:\n        path: "+history+"\n")

			var out bytes.Buffer
			if err := Upgrade(t.Context(), &out, []string{"check", "-config", configPath, "-json"}); err != nil {
				t.Fatal(err)
			}

			var report upgrade.RehearsalReport
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(report.Warnings, func(warning string) bool {
				return strings.Contains(warning, "are not rehearsed")
			}) {
				t.Fatalf("rehearsal warnings %q do not say what the rehearsal left out", report.Warnings)
			}

			leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(configPath), "config.d", ".upgrade-rehearsal-*"))
			if err != nil || len(leftovers) != 0 {
				t.Fatalf("the rehearsal left %q behind (%v)", leftovers, err)
			}
		})
	}
}
