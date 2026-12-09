package app

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/prusa3d/prusa-connect/internal/app/config"
	"github.com/prusa3d/prusa-connect/internal/discovery"
)

// TestAFolderIsCheckedWithoutBeingCreated holds rule 35 of ADR-20261015-ejz: a folder
// that is missing is judged by the folder above it, and the check leaves
// nothing behind.
func TestAFolderIsCheckedWithoutBeingCreated(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	there := checkStorage(dir)
	require.True(t, there.Exists)
	require.True(t, there.Writable, there.Detail)

	missing := filepath.Join(dir, "uploads", "prints")
	check := checkStorage(missing)
	require.False(t, check.Exists)
	require.True(t, check.Writable, check.Detail)
	require.Equal(t, missing, check.Root)

	_, err := os.Stat(missing)
	require.ErrorIs(t, err, os.ErrNotExist, "the check created the folder")

	left, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, left, "the write probe was left behind")
}

// TestAFileIsNotAFolder refuses a path that names a file.
func TestAFileIsNotAFolder(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "storage")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))

	check := checkStorage(file)
	require.False(t, check.Writable)
	require.Equal(t, storageNotAFolder, check.Problem)
}

// TestAReadOnlyFolderIsRefused is the case the wizard has to catch before the
// confirm: the folder is there and this process may not write in it, so the
// mode bits alone would not tell.
func TestAReadOnlyFolderIsRefused(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only mode does not stop this process here")
	}

	dir := filepath.Join(t.TempDir(), "locked")
	require.NoError(t, os.Mkdir(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	check := checkStorage(dir)
	require.True(t, check.Exists)
	require.False(t, check.Writable)
	require.Equal(t, storageNotWritable, check.Problem)

	under := checkStorage(filepath.Join(dir, "uploads"))
	require.False(t, under.Writable, "a folder under a read-only one was judged writable")

	_, err := storageRootOf(dir, ownedPaths{})
	require.Error(t, err, "the confirm took a folder it cannot write")
}

// TestTheBannerNamesWhereToOpenTheWizard is what a person who started a
// downloaded binary reads: the address on this machine first, then this
// machine on the network, and https once the API is encrypted.
func TestTheBannerNamesWhereToOpenTheWizard(t *testing.T) {
	t.Parallel()

	names := []string{"printbox", "10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4"}

	everywhere := browserAddresses(config.Listener{Addr: ":8080"}, names)
	require.Equal(t, []string{
		"http://localhost:8080", "http://10.0.0.1:8080", "http://10.0.0.2:8080", "http://10.0.0.3:8080",
	}, everywhere)
	require.Len(t, everywhere, maxAnnouncedAddresses+1)

	bound := browserAddresses(config.Listener{
		Addr: "192.168.1.10:9090",
		TLS:  config.TLS{Certificate: "/c.pem", Key: "/k.pem"},
	}, names)
	require.Equal(t, []string{"https://192.168.1.10:9090"}, bound)
}

// TestTheRankedAddressesDecideTheNamesAndTheBanner is the order a certificate
// and the banner take from the ranking: the adapter the route leaves through
// first, a WSL switch after it, and every address still there.
func TestTheRankedAddressesDecideTheNamesAndTheBanner(t *testing.T) {
	t.Parallel()

	up := net.FlagUp | net.FlagBroadcast | net.FlagMulticast
	ranked := addressStrings(discovery.RankHostInterfaces([]discovery.HostInterface{
		{Name: "vEthernet (WSL)", Flags: up, Prefixes: []netip.Prefix{netip.MustParsePrefix("172.22.16.1/20")}},
		{Name: "Ethernet", Flags: up, Prefixes: []netip.Prefix{netip.MustParsePrefix("192.168.10.23/24")}},
	}, netip.MustParseAddr("192.168.10.23")))

	require.Equal(t, []string{"192.168.10.23", "172.22.16.1"}, ranked)

	names := suggestedFor("Printbox.example.org", ranked)
	require.Equal(t, []string{"printbox", "printbox.local", "192.168.10.23", "172.22.16.1"}, names)

	require.Equal(t,
		[]string{"http://localhost:8080", "http://192.168.10.23:8080", "http://172.22.16.1:8080"},
		browserAddresses(config.Listener{Addr: ":8080"}, names))
}
