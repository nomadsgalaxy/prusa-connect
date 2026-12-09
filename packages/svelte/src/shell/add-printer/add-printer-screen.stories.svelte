<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import AddPrinterScreen from './add-printer-screen.svelte';
  import type { JoinedPrinter, PendingPrinter } from './types';

  const { Story } = defineMeta({
    title: 'Parts/Screen components/Add Printer',
    component: AddPrinterScreen,
  });

  const connection = {
    host: 'printers.example',
    port: 8080,
    tls: false,
    wsUrl: 'ws://printers.example:8080/p/ws',
    registerUrl: 'http://printers.example:8080/p/register',
    reason: 'page' as const,
  };

  // A saved address that this server no longer holds, which the page is
  // opened beside at an address it does hold.
  const old = {
    ...connection,
    host: '192.168.1.50',
    wsUrl: 'ws://192.168.1.50:8080/p/ws',
    registerUrl: 'http://192.168.1.50:8080/p/register',
    reason: 'saved' as const,
  };

  const pending: PendingPrinter[] = [
    {
      code: 'K7QF2RXA9C',
      fingerprint: 'a1b2c3d4e5f60718',
      model: 'MK4S',
      firmware: '6.5.1',
      serial: 'CZPX4021X004XK12345',
    },
    {
      code: 'M3PZ9WQHTE',
      fingerprint: '99ffee8877665544',
      model: 'CORE One',
      firmware: '6.4.0',
    },
  ];

  // A printer the server already has, asking to join again.
  const asking: PendingPrinter = {
    code: 'K7QF2RXA9C',
    fingerprint: 'a1b2c3d4e5f60718',
    model: 'MK4S',
    firmware: '6.5.1',
    serial: 'CZPX4021X004XK12345',
    replaces: { deviceId: 'd-1', name: 'Workshop MK4S' },
  };

  const joined: JoinedPrinter[] = [
    {
      deviceId: 'd-1',
      name: 'MK4S CZPX4021X004XK12345',
      model: 'MK4S',
      href: '/printers/d-1',
    },
  ];

  const ports = {
    printersHref: '/printers',
    admission: 'approval' as const,
    pending: [],
    joining: [],
    joined: [],
    refused: undefined,
    onBegin: () => undefined,
    onReplaceAddress: () => undefined,
    onApprove: () => undefined,
    onReject: () => undefined,
  };
</script>

<!--
  One story per step, then the states of the waiting step a person meets:
  nothing yet, two printers asking, a printer approved and connecting, a
  printer turned away, and the help that opens when nothing comes.
-->

<Story name="Prepare The File" args={{ ...ports, connection }} />

<Story
  name="Prepare The File – Own Authority"
  args={{
    ...ports,
    connection: { ...connection, tls: true, customCert: true },
    authority: new Blob(['DER'], { type: 'application/pkix-cert' }),
  }}
/>

<Story
  name="Prepare The File – Own Authority Missing"
  args={{
    ...ports,
    connection: { ...connection, tls: true, customCert: true },
    authority: null,
    docsHref: 'https://docs.example/',
  }}
/>

<!-- Where the address in the file comes from. -->
<Story
  name="Address Saved In The Settings"
  args={{
    ...ports,
    connection: { ...connection, reason: 'saved' },
    addressHref: '/settings/server/network',
  }}
/>

<Story
  name="Address Set In The Configuration File"
  args={{
    ...ports,
    connection: { ...connection, reason: 'saved', fixed: true },
    addressHref: '/settings/server/network',
  }}
/>

<Story
  name="Address Found By The Server"
  args={{
    ...ports,
    connection: { ...connection, host: '192.168.1.9', reason: 'detected' },
    addressHref: '/settings/server/network',
  }}
/>

<Story
  name="Address Is A Local Name"
  args={{
    ...ports,
    connection: { ...connection, host: 'printers.local', reason: 'saved' },
    addressHref: '/settings/server/network',
  }}
/>

<!-- A saved address the server no longer holds. -->
<Story
  name="Stale Address, Replace It"
  args={{
    ...ports,
    connection: { ...old, stale: { replace: '192.168.1.9' } },
    addressHref: '/settings/server/network',
  }}
/>

<Story
  name="Stale Address, Replacing"
  args={{
    ...ports,
    connection: { ...old, stale: { replace: '192.168.1.9' } },
    addressSaving: true,
  }}
/>

<Story
  name="Stale Address, Replacement Refused"
  args={{
    ...ports,
    connection: { ...old, stale: { replace: '192.168.1.9' } },
    addressError: { code: 'core.auth/ACCESS_DENIED', status: 403 },
  }}
/>

<Story
  name="Stale Address, Check It"
  args={{
    ...ports,
    connection: { ...old, stale: { check: '192.168.1.9' } },
    addressHref: '/settings/server/network',
  }}
/>

<Story
  name="Stale Address Over HTTPS"
  args={{
    ...ports,
    connection: {
      ...old,
      tls: true,
      wsUrl: 'wss://192.168.1.50:8080/p/ws',
      registerUrl: 'https://192.168.1.50:8080/p/register',
      stale: { replace: '192.168.1.9' },
    },
  }}
/>

<Story
  name="Stale Address In The Configuration File"
  args={{
    ...ports,
    connection: {
      ...old,
      fixed: true,
      stale: { replace: '192.168.1.9' },
    },
    addressHref: '/settings/server/network',
  }}
/>

<Story
  name="On The Printer"
  args={{ ...ports, connection, initialStep: 'printer' }}
/>

<Story
  name="Waiting For The Printer"
  args={{ ...ports, connection, initialStep: 'waiting' }}
/>

<Story
  name="Two Printers Asking"
  args={{ ...ports, connection, pending, initialStep: 'waiting' }}
/>

<!-- The server already has this machine, so the card says which printer the
     request would take the place of. -->
<Story
  name="A Printer Asking Again"
  args={{
    ...ports,
    connection,
    pending: [asking],
    initialStep: 'waiting',
  }}
/>

<Story
  name="Joining Without Approval"
  args={{
    ...ports,
    connection,
    admission: 'automatic',
    pending: pending.slice(0, 1),
    initialStep: 'waiting',
  }}
/>

<Story
  name="Approved And Connecting"
  args={{
    ...ports,
    connection,
    joining: [{ code: 'K7QF2RXA9C', model: 'MK4S' }],
    initialStep: 'waiting',
  }}
/>

<Story
  name="Refused At The Door"
  args={{
    ...ports,
    connection,
    refused: { reason: 'unknown_credentials', model: 'MK4S' },
    initialStep: 'waiting',
  }}
/>

<Story
  name="Help After A Quiet Wait"
  args={{ ...ports, connection, initialStep: 'waiting', helpAfterMs: 0 }}
/>

<Story
  name="Connected"
  args={{ ...ports, connection, joined, initialStep: 'waiting' }}
/>

<Story
  name="Printers Waiting Beside The Guide"
  args={{ ...ports, connection, pending }}
/>

<Story
  name="Still Arriving"
  args={{ ...ports, connection, admission: undefined }}
/>

<Story
  name="Refused"
  args={{
    ...ports,
    connection,
    error: { code: 'core.auth/ACCESS_DENIED', status: 403 },
  }}
/>
