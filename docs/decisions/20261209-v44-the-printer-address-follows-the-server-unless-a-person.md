---
title: "ADR-20261209-v44: The printer address follows the server unless a person chose one"
description: "The address in a printer's settings file is picked by one rule, stored only when it differs from what the server would choose, and replaceable after setup through an authenticated resource."
date: 2026-12-09
status: accepted
supersedes: []
amends: [ADR-20261015-ejz, ADR-20261025-qan]
tags:
  - adr
  - first-run
  - printers
---
# ADR-20261209-v44: The printer address follows the server unless a person chose one

- status: accepted
- supersedes in part [ADR-20261015-ejz](20261015-ejz-a-new-install-is-configured-by-a-wizard.md)
  rule 36, on when `core.frontend.printer_address` is written
- supersedes in part [ADR-20261025-qan](20261025-qan-a-printer-address-may-name-the-port-a-container-publishes.md)
  rule 3, on the port the key names while printers share the web listener
- date: 2026-12-09

<!-- nav:related -->
> [!NOTE]
> Index: [decisions](README.md) | Builds on [ADR-20261015-ejz](20261015-ejz-a-new-install-is-configured-by-a-wizard.md), [ADR-20261025-qan](20261025-qan-a-printer-address-may-name-the-port-a-container-publishes.md)

## rules

1. One function, `printerTarget` in `packages/svelte/src/domain/printer-address.ts`,
   picks the address a printer is told to dial. The wizard and the add-printer
   page both call it. Its order is the stored address, then the page's own host
   when a printer can reach it, then the server's first IPv4 address, then the
   page's host marked unreachable.
2. A loopback name, the unspecified address and a `.local` name are not an
   address a printer can be told. A page opened at one of them gets the
   server's first IPv4 address with the page's scheme and port.
3. A server that runs in a container whose addresses are its own
   (`contained` on the setup contract) offers no detected address. The wizard
   leaves the field empty there.
4. The wizard writes `core.frontend.printer_address` only when the value
   differs from what `printerTarget` gives with nothing stored. The test is
   `settledAddress`. Four cases always write the full origin: a port in the
   field, a host the person typed, printers with a listener of their own, and
   printer encryption.
5. An address that the wizard did not write follows the server. The summary
   says so.
6. A warning about a `.local` name says a printer "may not" resolve it.
7. The precedence of the address is the operator's `config.yaml`, then the
   record in `config.d/resources.json`, then `config.d/setup.yaml`, then the
   automatic address. The server writes `config.d/setup.yaml` only in the first
   run (ADR-20261015-ejz rule 7), so a change after setup goes to the record.
8. `GET /api/v1/printer-address` and `PUT /api/v1/printer-address` serve and
   store the address. The server's addresses ride on this authenticated
   resource and never on `GET /api/v1/ui`, which answers without a credential.
   `/ui` carries the effective address, read per request. A server in a
   container lists no addresses there, because none of them is one a printer
   can reach. The answer keeps `contained`.
9. A PUT is refused while the operator's `config.yaml` sets the key. An empty
   address records that the address follows the server and overrides a value
   in `config.d/setup.yaml`.

## enforcement

| rule | gate |
|---|---|
| 1, 2, 3 | `printer-address.test.ts`: every row of the target and stale-address tables, and the named limits |
| 2, 3, 6 | `step-encryption.svelte.test.ts`: loopback, `.local` and container pages prefill, and the `.local` hint shows |
| 4, 5 | `encryption.test.ts` and `step-summary.svelte.test.ts`: the automatic host is not written, the four cases are |
| 7, 9 | `printeraddress_test.go`: the precedence table, the refusal under an operator key and the empty address |
| 8 | `make api-check`; `httpapi` tests: both operations refuse a caller without the permission, `/ui` shows a stored value |

## rejected

| option | why not |
|---|---|
| the server's addresses on `GET /api/v1/ui` | it answers without a credential and would publish internal and VPN addresses |
| rewrite `config.d/setup.yaml` after setup | breaks ADR-20261015-ejz rule 7 |
| follow the server on an install with printer encryption | the printers' certificate names the host, so a changed address breaks the handshake |
| the wizard always writes the detected address | the stored value goes stale when the server's address changes |

## open items

- Printers do not all resolve `.local` names. The rule says "may not" until a
  printer is checked against one.
- An install with printer or web encryption keeps a stored address and gets the
  add-printer page's note when it goes stale.
