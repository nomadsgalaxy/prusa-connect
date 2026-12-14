package httpapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/prusa3d/prusa-connect/internal/transport/http/httpfault"
)

const printerAddressPath = "/api/v1/printer-address"

// The places the printer address comes from, in the order they win.
const (
	// PrinterAddressFromFile is core.frontend.printer_address in the operator's
	// configuration file, which the API does not write.
	PrinterAddressFromFile = "operator_file"
	// PrinterAddressFromSettings is the address a person stored through this API.
	PrinterAddressFromSettings = "settings"
	// PrinterAddressFromSetup is core.frontend.printer_address in the file the
	// setup wizard wrote.
	PrinterAddressFromSetup = "setup"
	// PrinterAddressAutomatic is no stored address: the page uses the address
	// it was opened at, or the one this server detects.
	PrinterAddressAutomatic = "automatic"
)

// PrinterAddressSettings is the origin printers dial, and what this server
// knows about its own addresses. The composition root satisfies it, because
// it holds the operator's file and the machine-owned file together.
type PrinterAddressSettings interface {
	// PrinterAddress is the address in force, where it comes from, and this
	// machine's addresses as they are now.
	PrinterAddress(ctx context.Context) (PrinterAddressState, error)
	// SetPrinterAddress stores the address and applies it at once. An empty
	// address stores that the address follows the server.
	SetPrinterAddress(ctx context.Context, address string) (PrinterAddressState, error)
	// EffectivePrinterAddress is the address in force, for the unauthenticated
	// settings answer. It is read at every request and reads no interface.
	EffectivePrinterAddress() string
}

// PrinterAddressHost is one address of this server, the interface that holds
// it and the kind of that interface.
type PrinterAddressHost struct {
	Address   string `json:"address"          doc:"An IPv4 address of this machine."                                                                                                                                                                                                                                                                 example:"192.168.1.10"`
	Interface string `json:"interface"        doc:"The name the operating system gives the network interface that holds the address."                                                                                                                                                                                                                example:"eth0"`
	Kind      string `json:"kind"             doc:"What the interface is: network for a LAN or Wi-Fi adapter a printer may be on, virtual for a host-only network of a container or a virtual machine, tunnel for a VPN or an overlay."                                                                                                                                                 enum:"network,virtual,tunnel"`
	Origin    string `json:"origin,omitempty" doc:"The origin a printer dials at this address: the scheme and port of the listener printers use, which is their own when they have one and the API's otherwise. Absent when that listener does not answer at this address: it is bound to another address or to loopback, or its port is not fixed." example:"http://192.168.1.10:8080"`
}

// PrinterAddressState is the printer address and the addresses this server
// can be reached at.
type PrinterAddressState struct {
	Address   string               `json:"address,omitempty" doc:"The origin printers dial, such as http://192.168.1.50:8080. Absent when none is stored, and the page then uses the address it was opened at or the first of hosts."`
	Source    string               `json:"source"            doc:"Where address comes from: operator_file for core.frontend.printer_address in the configuration file, settings for the value stored through this API, setup for the file the setup wizard wrote, and automatic when none is stored. Only settings and automatic can be changed through this API." enum:"operator_file,settings,setup,automatic"`
	Hosts     []PrinterAddressHost `json:"hosts"             doc:"The IPv4 addresses of this machine on the networks it is up on, best first, each with the interface that holds it. Read at every request. Empty when the server runs in a container."                                                                                                                                                          nullable:"false"`
	Contained bool                 `json:"contained"         doc:"True when this server runs in a container whose addresses are its own, so none of its addresses is one a printer can reach and hosts is empty."`
}

type printerAddressOutput struct {
	Body PrinterAddressState
}

type setPrinterAddressInput struct {
	Body struct {
		Address string `json:"address" doc:"The origin printers dial: an http or https scheme, a host and an optional port, with no path. Empty stores that the address follows the server, and replaces a value from the setup wizard's file." maxLength:"253" example:"http://192.168.1.50:8080"`
	}
}

func registerPrinterAddress(api huma.API, cfg Config) {
	register(api, huma.Operation{
		OperationID: "get-printer-address",
		Method:      http.MethodGet,
		Path:        printerAddressPath,
		Summary:     "The address printers dial and the addresses of this server",
		Description: "Reports the origin the add-printer page writes into a printer's settings file, " +
			"where it comes from, and this machine's own addresses, best first. The addresses are " +
			"read at every request, so a change of the machine's address shows with no restart. " +
			"Unlike get-ui-settings it takes a credential, because the addresses are not for a " +
			"caller who can only reach the port. It takes view_resource on the link resource kind, " +
			"which every org viewer holds.",
		Tags:   []string{"discovery"},
		Errors: discoveryErrors,
	}, func(ctx context.Context, _ *struct{}) (*printerAddressOutput, error) {
		if err := requireDiscoveryView(ctx, cfg.Grants, "the printer address"); err != nil {
			return nil, err
		}

		if cfg.PrinterAddress == nil {
			return &printerAddressOutput{Body: PrinterAddressState{
				Source: PrinterAddressAutomatic, Hosts: []PrinterAddressHost{},
			}}, nil
		}

		state, err := cfg.PrinterAddress.PrinterAddress(ctx)
		if err != nil {
			return nil, httpfault.Unexpected("read the printer address").Wrap(err)
		}

		return &printerAddressOutput{Body: state}, nil
	})

	register(api, huma.Operation{
		OperationID: "set-printer-address",
		Method:      http.MethodPut,
		Path:        printerAddressPath,
		Summary:     "Store the address printers dial",
		Description: "Stores the origin in the machine-owned file and applies it at once, with no " +
			"restart: get-ui-settings and the add-printer page answer it from the next request. An " +
			"empty address stores that the address follows the server, and replaces a value from the " +
			"setup wizard's file. The server refuses the write with RESOURCE_NOT_WRITABLE while the " +
			"configuration file sets core.frontend.printer_address, because that file wins. It takes " +
			"configure_resource on the link resource kind, which every org administrator holds. " +
			"A build older than this one refuses to start while the machine-owned file holds " +
			"printer_address; remove the member to start it.",
		Tags:   []string{"discovery"},
		Errors: append(discoveryErrors, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity),
	}, func(ctx context.Context, in *setPrinterAddressInput) (*printerAddressOutput, error) {
		if err := requireKindAdmin(ctx, cfg.Grants, discoveryKind, "the printer address"); err != nil {
			return nil, err
		}

		if cfg.PrinterAddress == nil {
			return nil, httpfault.ResourceNotFound(PrinterAddressReference)
		}

		state, err := cfg.PrinterAddress.SetPrinterAddress(ctx, in.Body.Address)
		if err != nil {
			return nil, err
		}

		return &printerAddressOutput{Body: state}, nil
	})
}
