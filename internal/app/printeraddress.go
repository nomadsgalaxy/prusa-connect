package app

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"

	"github.com/prusa3d/prusa-connect/internal/app/config"
	"github.com/prusa3d/prusa-connect/internal/app/resource"
	"github.com/prusa3d/prusa-connect/internal/discovery"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpapi"
	"github.com/prusa3d/prusa-connect/internal/transport/http/httpfault"
)

// printerAddressKey is the key the operator's file may set, and then wins.
const printerAddressKey = "core.frontend.printer_address"

// printerAddressStore is the part of the resource store that keeps the
// printer address a person chose, in the machine-owned file.
type printerAddressStore interface {
	PrinterAddress() (address string, recorded bool, err error)
	RecordPrinterAddress(address string) error
}

// printerAddressService is the origin printers dial. The operator's file wins
// over the stored value, which wins over the setup wizard's file, so a person
// can change what the wizard wrote and never what the operator wrote.
type printerAddressService struct {
	store printerAddressStore
	// configured is core.frontend.printer_address after the operator's file
	// and the wizard's file were merged. fromOperator says the first of the
	// two set it.
	configured   string
	fromOperator bool
	operatorFile string
	hosts        func() (addresses []discovery.RankedAddress, contained bool)
	// scheme, bind and port are where printers connect: their own listener
	// when a connector asked for one, otherwise the API's. bind is the host
	// the listener is bound to, empty for every address. port is empty while
	// the address names none, as ":0" does.
	scheme, bind, port string

	// mu makes the write to the file and the change to the value one step.
	mu       sync.RWMutex
	recorded bool
	stored   string
}

var _ httpapi.PrinterAddressSettings = (*printerAddressService)(nil)

// newPrinterAddress reads the stored address. Neither file stops the start. A
// stored value that cannot be read leaves the configuration in charge, and an
// operator's file that cannot be read counts as setting the address.
func newPrinterAddress(
	ctx context.Context, core config.Core, configPath string, store printerAddressStore,
	printers []deviceListener, logger *slog.Logger,
) *printerAddressService {
	discovery.LogHostInterfaces(ctx, logger)

	service := &printerAddressService{
		store: store, configured: core.Frontend.PrinterAddress, operatorFile: configPath,
		hosts: discovery.RankedHostAddresses,
	}
	service.scheme, service.bind, service.port = printerEndpoint(core, printers)

	written, err := config.Written(configPath)
	if err != nil {
		logger.WarnContext(ctx, "the configuration file could not be read for the printer address, "+
			"so it is treated as set there and cannot be changed through the API", "error", err)
	}

	_, service.fromOperator = written[printerAddressKey]
	service.fromOperator = service.fromOperator || err != nil

	stored, recorded, err := store.PrinterAddress()
	if err != nil {
		logger.WarnContext(ctx, "the stored printer address could not be read, so the configuration decides",
			"error", err)

		return service
	}

	service.stored, service.recorded = stored, recorded

	return service
}

// printerEndpoint is the scheme, bind host and port printers dial: the first
// listener a connector asked for, and the API's own while none did. A listener is secure
// when it holds a certificate.
func printerEndpoint(core config.Core, printers []deviceListener) (scheme, bind, port string) {
	addr, secure := core.API.Addr, core.API.TLS.Enabled()

	if len(printers) > 0 {
		addr, secure = printers[0].spec.Addr, printers[0].spec.TLS != nil
	}

	scheme = "http"
	if secure {
		scheme = "https"
	}

	if host, listening, err := net.SplitHostPort(addr); err == nil && listening != "0" {
		bind, port = host, listening
	}

	return scheme, bind, port
}

// originAt is the origin a printer dials at an address of this machine, empty
// while the port is not known or the listener does not answer at that address.
func (s *printerAddressService) originAt(host string) string {
	if s.port == "" || !s.listensAt(host) {
		return ""
	}

	return s.scheme + "://" + net.JoinHostPort(host, s.port)
}

// listensAt says whether the listener answers at an address of this machine.
// A wildcard bind answers at every one, a loopback bind at none a printer can
// reach, and a bind to one address at that address only.
func (s *printerAddressService) listensAt(host string) bool {
	if s.bind == "" {
		return true
	}

	bound, err := netip.ParseAddr(s.bind)
	if err != nil {
		return false
	}

	// [::ffff:0.0.0.0] binds every IPv4 address too, and netip reports it as
	// unspecified only once it is unmapped.
	bound = bound.Unmap()

	switch {
	case bound.IsUnspecified():
		return true
	case bound.IsLoopback():
		return false
	}

	at, err := netip.ParseAddr(host)

	return err == nil && at.Unmap() == bound
}

// PrinterAddress is httpapi.PrinterAddressSettings.
func (s *printerAddressService) PrinterAddress(context.Context) (httpapi.PrinterAddressState, error) {
	return s.state(), nil
}

// EffectivePrinterAddress is httpapi.PrinterAddressSettings. It follows a
// stored change at once, which the value core.frontend holds from the start
// does not.
func (s *printerAddressService) EffectivePrinterAddress() string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	address, _ := s.effective()

	return address
}

// SetPrinterAddress stores the address first and then applies it, so a write
// the file refused leaves the value as it was.
func (s *printerAddressService) SetPrinterAddress(
	_ context.Context, address string,
) (httpapi.PrinterAddressState, error) {
	address = strings.TrimSpace(address)

	if err := config.ValidPrinterAddress(address); err != nil {
		return httpapi.PrinterAddressState{}, httpfault.RequestInvalid("body.address",
			"an origin such as https://printers.example.com, or empty", err.Error())
	}

	s.mu.Lock()

	if s.fromOperator {
		s.mu.Unlock()

		return httpapi.PrinterAddressState{}, httpfault.ResourceNotWritable(
			httpapi.PrinterAddressReference, string(resource.SourceFile), s.operatorFile)
	}

	if err := s.store.RecordPrinterAddress(address); err != nil {
		s.mu.Unlock()

		return httpapi.PrinterAddressState{}, httpfault.Unexpected("store the printer address").Wrap(err)
	}

	s.stored, s.recorded = address, true
	s.mu.Unlock()

	return s.state(), nil
}

// state reads this machine's addresses at every call, so a change of the
// machine's address shows with no restart. The lock covers the value only,
// because listing the interfaces must not hold up a reader. A server in a
// container lists no addresses, because none of them is one a printer can
// reach.
func (s *printerAddressService) state() httpapi.PrinterAddressState {
	s.mu.RLock()
	address, source := s.effective()
	s.mu.RUnlock()

	addresses, contained := s.hosts()
	if contained {
		addresses = nil
	}

	hosts := make([]httpapi.PrinterAddressHost, 0, len(addresses))
	for _, one := range addresses {
		hosts = append(hosts, httpapi.PrinterAddressHost{
			Address: one.Addr.String(), Interface: one.Interface, Kind: one.Kind,
			Origin: s.originAt(one.Addr.String()),
		})
	}

	return httpapi.PrinterAddressState{Address: address, Source: source, Hosts: hosts, Contained: contained}
}

// effective is the address in force and where it comes from: the operator's
// file, then the stored value, then the setup wizard's file.
func (s *printerAddressService) effective() (address, source string) {
	switch {
	case s.fromOperator:
		return s.configured, httpapi.PrinterAddressFromFile
	case s.recorded && s.stored != "":
		return s.stored, httpapi.PrinterAddressFromSettings
	case s.recorded || s.configured == "":
		return "", httpapi.PrinterAddressAutomatic
	default:
		return s.configured, httpapi.PrinterAddressFromSetup
	}
}
