<!--
  This product's add-printer page: the library's guide, fed this server's own
  address, how this server admits printers, and the registrations the event
  stream keeps current.

  The file is built from the address the server holds for printers, or from
  the one `printerTarget` picks when it holds none: the address this page was
  served on, or the server's own address in place of a loopback or `.local`
  page. When the server holds an address it no longer has, the page says so
  and offers to store the one this page is open at. The server is read once
  on the page's open; if it does not answer, the page writes what the
  server's settings name and draws no note. Whether a person
  approves each printer is read from the server and never guessed. A printer
  counts as the one just added when its approval, its arrival or its refusal
  came after the guide began to wait.
-->
<script lang="ts">
  import {
    AddPrinterScreen,
    type JoinedPrinter,
    type JoiningPrinter,
    type PendingPrinter,
    printerHref,
  } from '@prusa/connect-ui/shell';
  import {
    printerTarget,
    settledAddress,
    staleAddress,
  } from '@prusa/connect-ui/domain';
  import { deviceIdOf } from '@prusa/connect-ui/data';
  import { onMount } from 'svelte';

  import { client } from '../client';
  import { PATHS } from '../routes';
  import type { AppContext } from '../screens';
  import { PrinterAuthority } from '../stores/printer-authority.svelte';

  let {
    ctx,
    // The address this page is opened at. A test hands in one of its own.
    at = new URL(window.location.href),
  }: { ctx: AppContext; at?: URL } = $props();

  const registrations = $derived(ctx.registrations);
  const authority = new PrinterAuthority(client);

  // The paths a printer dials are the connector's, not this page's, and they
  // are fixed: `internal/connector/xbuddy/xbuddy.go` mounts /p/register and
  // /p/ws and nothing configures them.
  const REGISTER_PATH = '/p/register';
  const WEBSOCKET_PATH = '/p/ws';

  const DEFAULT_PORTS = { 'http:': 80, 'https:': 443 };

  const ARRIVED = 'com.prusa.connect.device.arrived';

  const stored = $derived(ctx.printerAddress);
  const held = $derived(stored.state);
  // The page waits for the one read, so the file is never drawn from the
  // fallback and then changed under a person's hand.
  const ready = $derived(stored.loaded || stored.error !== undefined);

  // When the read fails, the server's own settings still name the address
  // they always did, and there are no hosts to compare it with.
  const input = $derived({
    saved: held === undefined ? ctx.settings.printerAddress : held.address,
    page: at,
    hosts: held?.hosts.map((host) => host.address) ?? [],
  });
  const target = $derived(printerTarget(input));
  // The server validated the address as a bare http or https origin.
  const address = $derived(target.origin);
  const fixed = $derived(held?.source === 'operator_file');
  // With no hosts to compare, nothing is stale.
  const stale = $derived(staleAddress(input));
  const tls = $derived(address.protocol === 'https:');

  const connection = $derived({
    host: address.hostname,
    port:
      address.port === ''
        ? DEFAULT_PORTS[tls ? 'https:' : 'http:']
        : Number(address.port),
    tls,
    customCert: ctx.settings.printerCustomCa,
    wsUrl: `${tls ? 'wss' : 'ws'}://${address.host}${WEBSOCKET_PATH}`,
    registerUrl: `${address.origin}${REGISTER_PATH}`,
    reason: target.reason,
    fixed,
    stale,
  });

  // The replacement keeps the saved scheme and port and changes the host. An
  // address that is the one the server finds on its own is stored as empty,
  // so it keeps following the server.
  const replaceAddress = (host: string): void => {
    // The host is an IPv4 address, so it needs no brackets.
    const port = address.port === '' ? '' : `:${address.port}`;
    const next = `${address.protocol}//${host}${port}`;
    const automatic = printerTarget({ ...input, saved: undefined }).origin;
    void stored.set(settledAddress(next, automatic.origin));
  };

  // When the person began to add a printer. Approvals and refusals before it
  // belong to an earlier printer.
  let since = $state(Date.now());

  // The devices that dialled in while this page was open. A printer that
  // joined stays joined here when it drops again, and its arrival counts
  // whichever of the two frames the stream delivers first. Replaced as a
  // whole, never edited in place (svelte-5.md).
  let arrivals = $state.raw<ReadonlySet<string>>(new Set());

  /**
   * What a person reads for a model, and what the guide draws it by. A
   * registration carries the code some firmware reports where a model name is
   * expected, and the model vocabulary turns it into the name the machine is
   * sold as and into the row's own spelling, which the drawings are filed
   * under. The row's icon key names a family and no drawing.
   */
  const described = (
    model: string | undefined,
  ): { model: string | undefined; icon: string | undefined } => {
    const entry = ctx.deviceModels.entryOf(model);

    return { model: entry?.display_name ?? model, icon: entry?.model };
  };

  // The printer a request would take the place of is named from the printers
  // this person can read, so the name of one they cannot read is never shown.
  const replaced = (replaces: PendingPrinter['replaces']) =>
    replaces === undefined
      ? undefined
      : {
          ...replaces,
          name: ctx.fleet.devices.find((row) => row.id === replaces.deviceId)
            ?.name,
        };

  const pending = $derived<PendingPrinter[]>(
    registrations.pending.map((row) => ({
      ...row,
      ...described(row.model),
      reported: row.model,
      replaces: replaced(row.replaces),
    })),
  );

  const recent = $derived(
    registrations.approvals.filter((approval) => approval.at >= since),
  );

  // A printer has joined once its device dialled in while this page was open,
  // or is connected now.
  const arrived = (deviceId: string | undefined) => {
    if (deviceId === undefined) return undefined;
    const device = ctx.fleet.devices.find((row) => row.id === deviceId);

    return device !== undefined && (arrivals.has(deviceId) || device.connected)
      ? device
      : undefined;
  };

  const joined = $derived<JoinedPrinter[]>(
    recent.flatMap((approval) => {
      const device = arrived(approval.deviceId);
      if (device === undefined) return [];
      const { model, icon } = described(device.model);

      return [
        {
          deviceId: device.id,
          name: device.name,
          model,
          icon,
          reported: device.model,
          href: printerHref(device.id),
        },
      ];
    }),
  );

  const joining = $derived<JoiningPrinter[]>(
    recent
      .filter((approval) => arrived(approval.deviceId) === undefined)
      .map((approval) => ({
        code: approval.code,
        serial: approval.serial,
        ...described(approval.model),
      })),
  );

  const refused = $derived.by(() => {
    // A caller that presented no identity is not a printer: a browser tab or
    // a port scanner knocking on the wire.
    const last = registrations.refusals.find(
      (one) => one.at >= since && one.digest !== undefined,
    );
    if (last === undefined) return undefined;

    return { reason: last.reason, ...described(last.model) };
  });

  onMount(() => {
    void stored.load();
    void registrations.load();
    void ctx.deviceModels.read();
    if (connection.customCert && connection.tls) void authority.load();

    return ctx.fleet.subscribe((event) => {
      if (event.type !== ARRIVED) return;
      const id = deviceIdOf(event);
      if (id !== undefined && !arrivals.has(id)) {
        arrivals = new Set([...arrivals, id]);
      }
    });
  });
</script>

<AddPrinterScreen
  {connection}
  admission={ready ? ctx.settings.printerAdmission : undefined}
  {pending}
  {joining}
  {joined}
  {refused}
  printersHref="/printers"
  addressHref={PATHS.settingsServerNetwork}
  addressSaving={stored.saving}
  addressError={stored.error}
  onReplaceAddress={replaceAddress}
  error={registrations.error}
  authority={authority.file}
  docsHref={ctx.settings.documentation}
  onBegin={() => {
    since = Date.now();
  }}
  onApprove={(code: string) => {
    void registrations.approve(code);
  }}
  onReject={(code: string) => {
    void registrations.reject(code);
  }}
/>
