package discovery

import (
	"net"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"
)

func hostInterface(name string, flags net.Flags, prefixes ...string) HostInterface {
	held := HostInterface{Name: name, Flags: flags}

	for _, prefix := range prefixes {
		held.Prefixes = append(held.Prefixes, netip.MustParsePrefix(prefix))
	}

	return held
}

const upFlags = net.FlagUp | net.FlagBroadcast | net.FlagMulticast

// TestRankHostInterfaces is the order a printer is offered the server's
// addresses in. Every row also checks that nothing was dropped or invented,
// because the certificate names and the banner use the same list.
func TestRankHostInterfaces(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		interfaces []HostInterface
		route      string
		want       []string
	}{
		{
			name: "Windows lists the WSL switch before the Ethernet adapter",
			interfaces: []HostInterface{
				hostInterface("vEthernet (WSL)", upFlags, "172.22.16.1/20"),
				hostInterface("Ethernet", upFlags, "192.168.10.23/24"),
			},
			route: "192.168.10.23",
			want:  []string{"192.168.10.23", "172.22.16.1"},
		},
		{
			name: "a Hyper-V external switch carries the LAN address and is the route",
			interfaces: []HostInterface{
				hostInterface("Wi-Fi", upFlags, "10.1.1.5/24"),
				hostInterface("vEthernet (External)", upFlags, "192.168.1.5/24"),
			},
			route: "192.168.1.5",
			want:  []string{"192.168.1.5", "10.1.1.5"},
		},
		{
			name: "with no route an ordinary interface beats docker0",
			interfaces: []HostInterface{
				hostInterface("docker0", upFlags, "172.17.0.1/16"),
				hostInterface("eth0", upFlags, "192.168.1.10/24"),
			},
			want: []string{"192.168.1.10", "172.17.0.1"},
		},
		{
			name: "a full-tunnel VPN holds the route and ranks last",
			interfaces: []HostInterface{
				hostInterface("wg0", upFlags|net.FlagPointToPoint, "10.8.0.2/32"),
				hostInterface("eth0", upFlags, "192.168.1.10/24"),
			},
			route: "10.8.0.2",
			want:  []string{"192.168.1.10", "10.8.0.2"},
		},
		{
			name: "a tunnel known only by its name ranks last",
			interfaces: []HostInterface{
				hostInterface("tailscale0", upFlags, "100.100.1.2/32"),
				hostInterface("eth0", upFlags, "192.168.1.10/24"),
			},
			route: "100.100.1.2",
			want:  []string{"192.168.1.10", "100.100.1.2"},
		},
		{
			name: "a /32 tunnel address is kept and ranks last",
			interfaces: []HostInterface{
				hostInterface("tailscale0", upFlags, "100.101.102.103/32"),
				hostInterface("eth0", upFlags, "192.168.1.10/24"),
			},
			want: []string{"192.168.1.10", "100.101.102.103"},
		},
		{
			// The known limit: no flag and no name, so the tunnel looks like a
			// network card and its route address wins.
			name: "an unflagged, unnamed tunnel that holds the route ranks first",
			interfaces: []HostInterface{
				hostInterface("Corp", upFlags, "10.50.0.7/24"),
				hostInterface("eth0", upFlags, "192.168.1.10/24"),
			},
			route: "10.50.0.7",
			want:  []string{"10.50.0.7", "192.168.1.10"},
		},
		{
			name:       "a bridged container has one interface and keeps it",
			interfaces: []HostInterface{hostInterface("eth0", upFlags, "172.17.0.2/16")},
			route:      "172.17.0.2",
			want:       []string{"172.17.0.2"},
		},
		{
			name: "a Docker host ranks both bridges after the NIC",
			interfaces: []HostInterface{
				hostInterface("docker0", upFlags, "172.17.0.1/16"),
				hostInterface("br-0123456789ab", upFlags, "172.18.0.1/16"),
				hostInterface("eth0", upFlags, "192.168.1.10/24"),
			},
			route: "192.168.1.10",
			want:  []string{"192.168.1.10", "172.17.0.1", "172.18.0.1"},
		},
		{
			name: "inside a tier RFC 1918 comes before 100.64.0.0/10 before the rest",
			interfaces: []HostInterface{
				hostInterface("eth1", upFlags, "203.0.113.9/24"),
				hostInterface("eth2", upFlags, "100.70.0.3/16"),
				hostInterface("eth0", upFlags, "10.0.0.4/8"),
			},
			want: []string{"10.0.0.4", "100.70.0.3", "203.0.113.9"},
		},
		{
			name: "two addresses of one class keep the order the system gave",
			interfaces: []HostInterface{
				hostInterface("eth1", upFlags, "192.168.2.9/24"),
				hostInterface("eth0", upFlags, "192.168.1.9/24"),
			},
			want: []string{"192.168.2.9", "192.168.1.9"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var route netip.Addr
			if tc.route != "" {
				route = netip.MustParseAddr(tc.route)
			}

			got := make([]netip.Addr, 0, len(tc.want))
			literals := make([]string, 0, len(tc.want))

			for _, one := range RankHostInterfaces(tc.interfaces, route) {
				got = append(got, one.Addr)
				literals = append(literals, one.Addr.String())
			}

			require.Equal(t, tc.want, literals)
			require.ElementsMatch(t, held(tc.interfaces), got, "the ranking is a permutation of the input")
		})
	}
}

// TestReachablePrefix is the filter the interface listing applies before ranking.
// It shares the network-address rule with hostAddress, so a /31 or /32 holds
// a host address and is kept.
func TestReachablePrefix(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		prefix string
		want   bool
	}{
		{"an ordinary LAN address", "192.168.1.10/24", true},
		{"a /32 tunnel address", "100.101.102.103/32", true},
		{"a /31 point-to-point address", "10.0.0.1/31", true},
		{"the network address of its prefix", "172.18.0.0/16", false},
		{"a link-local address", "169.254.3.4/16", false},
		{"a loopback address", "127.0.0.1/8", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			addr, network, err := net.ParseCIDR(tc.prefix)
			require.NoError(t, err)

			network.IP = addr

			_, valid := reachablePrefix(network)
			require.Equal(t, tc.want, valid)
		})
	}
}

func held(interfaces []HostInterface) []netip.Addr {
	var out []netip.Addr

	for _, iface := range interfaces {
		for _, prefix := range iface.Prefixes {
			out = append(out, prefix.Addr())
		}
	}

	return out
}

// A container is only "contained" when the addresses are its own: the route
// leaves through a veth link. A host with a Docker bridge is not.
func TestContainedIn(t *testing.T) {
	t.Parallel()

	veth := func(name string) bool { return name == "eth0" }
	lone := []HostInterface{hostInterface("eth0", upFlags, "172.17.0.2/16")}
	host := []HostInterface{hostInterface("eth1", upFlags, "192.168.1.5/24")}
	route := netip.MustParseAddr("172.17.0.2")

	require.True(t, containedIn(true, lone, route, veth))
	require.True(t, containedIn(true, lone, netip.Addr{}, veth), "no route and every candidate a veth")
	require.False(t, containedIn(false, lone, route, veth), "outside a container")
	require.False(t, containedIn(true, host, netip.MustParseAddr("192.168.1.5"), veth),
		"host networking inside a container")
	require.False(t, containedIn(true, nil, netip.Addr{}, veth), "no address at all")
}

// The interface name and the kind travel with each address, in the ranked
// order, so a page can say which adapter an address is on.
func TestRankHostInterfacesNamesTheInterfaceAndKind(t *testing.T) {
	t.Parallel()

	got := RankHostInterfaces([]HostInterface{
		hostInterface("wg0", upFlags|net.FlagPointToPoint, "10.8.0.2/32"),
		hostInterface("docker0", upFlags, "172.17.0.1/16"),
		hostInterface("eth1", upFlags, "10.0.0.4/24"),
		hostInterface("eth0", upFlags, "192.168.1.10/24"),
	}, netip.MustParseAddr("192.168.1.10"))

	require.Equal(t, []RankedAddress{
		{Addr: netip.MustParseAddr("192.168.1.10"), Interface: "eth0", Kind: KindNetwork},
		{Addr: netip.MustParseAddr("10.0.0.4"), Interface: "eth1", Kind: KindNetwork},
		{Addr: netip.MustParseAddr("172.17.0.1"), Interface: "docker0", Kind: KindVirtual},
		{Addr: netip.MustParseAddr("10.8.0.2"), Interface: "wg0", Kind: KindTunnel},
	}, got)
}
