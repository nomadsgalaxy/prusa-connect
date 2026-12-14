package discovery

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"
)

// HostInterface is one network interface of this machine with the addresses a
// printer or a browser might be given.
type HostInterface struct {
	Name  string
	Flags net.Flags
	// Prefixes carry the host address, so the address is Prefix.Addr().
	Prefixes []netip.Prefix
}

// routeProbe is a documentation address (RFC 5737) that no network carries.
// Connecting a UDP socket to it sends nothing and makes the kernel pick the
// local address its default route would use.
const (
	routeProbe    = "192.0.2.1:9"
	routeProbeFor = time.Second
)

// A tier says how likely an interface is to be the one a printer reaches this
// machine on. A lower tier ranks first.
type tier int

const (
	tierRoute tier = iota
	tierOrdinary
	tierVirtual
	tierTunnel
)

func (t tier) String() string {
	return [...]string{"route", "ordinary", "virtual", "tunnel"}[t]
}

// The kinds of address RankedAddress.Kind names. The route and ordinary tiers
// are both a network a printer may be on.
const (
	KindNetwork = "network"
	KindVirtual = "virtual"
	KindTunnel  = "tunnel"
)

func (t tier) kind() string {
	return [...]string{KindNetwork, KindNetwork, KindVirtual, KindTunnel}[t]
}

// RankedAddress is one address of this machine with the interface that holds
// it and the kind of that interface.
type RankedAddress struct {
	Addr      netip.Addr
	Interface string
	// Kind is KindNetwork, KindVirtual or KindTunnel.
	Kind string
}

// The address classes inside a tier, most likely first.
type class int

const (
	classPrivate class = iota
	classShared
	classOther
)

func (c class) String() string {
	return [...]string{"rfc1918", "cgnat", "other"}[c]
}

// sharedSpace is the carrier-grade NAT range of RFC 6598, which VPN overlays
// such as Tailscale also hand out.
var sharedSpace = netip.MustParsePrefix("100.64.0.0/10")

// Name prefixes, compared in lower case. A virtual interface is a host-only
// network that only a guest or a container on this machine is on, and Docker's
// own are found by dockerPlumbing. A tunnel is a VPN or an overlay.
var (
	virtualNames = []string{
		"virbr", "vmnet", "vboxnet",
		"vethernet (", "virtualbox host-only", "vmware network adapter",
	}
	tunnelNames = []string{
		"tun", "tap", "wg", "utun", "tailscale", "zt", "wireguard", "openvpn",
	}
)

// RankHostInterfaces orders the addresses of this machine by how likely a
// printer on the network reaches each one, and never drops one. Each comes
// with the interface that holds it and the kind of that interface.
//
// The address a default route would use for an outbound packet, route, comes
// first unless its interface is a tunnel: with a full-tunnel VPN the default
// route leaves through the tunnel and says nothing about the LAN. The route
// beats a virtual name because a Hyper-V external switch carries the real LAN
// address on a "vEthernet" adapter. Then ordinary interfaces, then virtual
// ones (WSL, Docker, VM host-only networks), then tunnels. Inside a tier
// RFC 1918 addresses come first, then 100.64.0.0/10, then the rest, and the
// order the system gave decides the remainder.
//
// A tunnel is found by the point-to-point flag or by a name. Whether Windows
// sets the point-to-point flag for WireGuard and OpenVPN adapters is
// unverified, so a tunnel with neither the flag nor a known name ranks as an
// ordinary interface.
func RankHostInterfaces(interfaces []HostInterface, route netip.Addr) []RankedAddress {
	type candidate struct {
		address RankedAddress
		tier    tier
		kind    class
	}

	var ranked []candidate

	for _, iface := range interfaces {
		for _, prefix := range iface.Prefixes {
			addr := prefix.Addr()
			found := tierOf(iface, addr, route)
			ranked = append(ranked, candidate{
				address: RankedAddress{Addr: addr, Interface: iface.Name, Kind: found.kind()},
				tier:    found,
				kind:    classOf(addr),
			})
		}
	}

	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].tier != ranked[j].tier {
			return ranked[i].tier < ranked[j].tier
		}

		return ranked[i].kind < ranked[j].kind
	})

	out := make([]RankedAddress, 0, len(ranked))
	for _, one := range ranked {
		out = append(out, one.address)
	}

	return out
}

func tierOf(iface HostInterface, addr, route netip.Addr) tier {
	switch {
	case isTunnel(iface):
		return tierTunnel
	case route.IsValid() && addr == route:
		return tierRoute
	case dockerPlumbing(iface.Name) || hasPrefix(iface.Name, virtualNames):
		return tierVirtual
	default:
		return tierOrdinary
	}
}

func isTunnel(iface HostInterface) bool {
	return iface.Flags&net.FlagPointToPoint != 0 || hasPrefix(iface.Name, tunnelNames)
}

func hasPrefix(name string, prefixes []string) bool {
	lower := strings.ToLower(name)

	return slices.ContainsFunc(prefixes, func(prefix string) bool {
		return strings.HasPrefix(lower, prefix)
	})
}

func classOf(addr netip.Addr) class {
	switch {
	case addr.IsPrivate():
		return classPrivate
	case sharedSpace.Contains(addr):
		return classShared
	default:
		return classOther
	}
}

// RankedHostAddresses is this machine's IPv4 addresses on the networks it is
// up on, best first, without loopback, link-local addresses, and the network
// address a tunnel or a bridge can report, which nothing reaches this machine
// at.
//
// contained is true when the process runs in a container and the addresses
// are the container's own, such as a bridge network's 172.17.x address that
// the network does not reach. Then no address here is one a printer can use.
func RankedHostAddresses() (addresses []RankedAddress, contained bool) {
	interfaces := hostInterfaces()
	route := routeSource()

	return RankHostInterfaces(interfaces, route), containedIn(inContainer(), interfaces, route, isVeth)
}

// LogHostInterfaces writes one line per interface that holds an address: its
// name, flags, tier, the classes of its addresses and whether it holds the
// route address. It carries no address, because the diagnostics bundle
// replaces every IP and the line has to survive that for a person who reads a
// tester's log to see why one address ranked first.
func LogHostInterfaces(ctx context.Context, logger *slog.Logger) {
	interfaces, route := hostInterfaces(), routeSource()

	for _, iface := range interfaces {
		classes := make([]string, 0, len(iface.Prefixes))
		holdsRoute := false
		best := tierTunnel

		for _, prefix := range iface.Prefixes {
			classes = append(classes, classOf(prefix.Addr()).String())
			holdsRoute = holdsRoute || (route.IsValid() && prefix.Addr() == route)
			best = min(best, tierOf(iface, prefix.Addr(), route))
		}

		logger.InfoContext(ctx, "host interface",
			"name", iface.Name, "flags", iface.Flags.String(), "tier", best.String(),
			"classes", strings.Join(classes, ","), "route", holdsRoute)
	}
}

// containedIn reports whether the addresses are a container's own: the process
// is in a container and the interface that carries the route address is a
// veth link. With no route every interface that holds an address has to be one.
func containedIn(inside bool, interfaces []HostInterface, route netip.Addr, veth func(string) bool) bool {
	if !inside {
		return false
	}

	if route.IsValid() {
		for _, iface := range interfaces {
			if slices.ContainsFunc(iface.Prefixes, func(p netip.Prefix) bool { return p.Addr() == route }) {
				return veth(iface.Name)
			}
		}

		return false
	}

	return len(interfaces) > 0 && !slices.ContainsFunc(interfaces, func(iface HostInterface) bool {
		return !veth(iface.Name)
	})
}

// hostInterfaces reads the interfaces that are up, with the addresses a
// browser or a printer can dial.
func hostInterfaces() []HostInterface {
	all, err := net.Interfaces()
	if err != nil {
		return nil
	}

	var out []HostInterface

	for _, iface := range all {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		addrs, addrErr := iface.Addrs()
		if addrErr != nil {
			continue
		}

		held := HostInterface{Name: iface.Name, Flags: iface.Flags}

		for _, addr := range addrs {
			if network, ok := addr.(*net.IPNet); ok {
				if prefix, valid := reachablePrefix(network); valid {
					held.Prefixes = append(held.Prefixes, prefix)
				}
			}
		}

		if len(held.Prefixes) > 0 {
			out = append(out, held)
		}
	}

	return out
}

// reachablePrefix is an interface address with its host bits kept, when it is
// an IPv4 address a browser or a printer can dial.
func reachablePrefix(network *net.IPNet) (netip.Prefix, bool) {
	prefix, valid := interfacePrefix(network)
	addr := prefix.Addr()

	return prefix, valid && addr.Is4() && !addr.IsLinkLocalUnicast() && hostAddress(addr, prefix.Bits())
}

// routeSource is the local address the default route sends from, or the
// invalid address when the machine has no route, as on a LAN with no gateway.
func routeSource() netip.Addr {
	// The connect of a UDP socket is a local call that sends nothing; the
	// deadline only bounds a resolver or a driver that stalls.
	ctx, cancel := context.WithTimeout(context.Background(), routeProbeFor)
	defer cancel()

	var dialer net.Dialer

	conn, err := dialer.DialContext(ctx, "udp4", routeProbe)
	if err != nil {
		return netip.Addr{}
	}

	defer func() { _ = conn.Close() }()

	local, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return netip.Addr{}
	}

	addr, _ := netip.AddrFromSlice(local.IP.To4())

	return addr
}
