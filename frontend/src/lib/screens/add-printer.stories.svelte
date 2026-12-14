<!--
  The add-printer guide over the story core. States it branches on: nothing
  waiting, printers waiting for approval, and the registrations list failing
  or being refused, and the address printers dial: found by the server in
  place of the loopback page the story is opened at, stored but no longer one
  the server has, still being read, and not readable. Joining, joined and refused-at-the-door rows come only from
  registration events on the live stream, which the story core holds open and
  never feeds, so those states are drawn by the library's own stories.
-->
<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import { failed, pending, refused } from '../../../test/story/api';
  import AppAt from '../../../test/story/app-at.svelte';
  import { json } from '../../test/stub';

  const { Story } = defineMeta({ title: 'Screens/Printers/Add printer' });

  const LIST = 'GET /api/v1/registrations';
  const ADDRESS = 'GET /api/v1/printer-address';

  // The guide draws nothing until the server's settings name how it admits
  // printers, and the story core's table does not hold them.
  const ui = () =>
    json(200, {
      api_reference: '/docs',
      dashboards: true,
      default_language: 'en',
      diagnostics: true,
      enabled: true,
      modules: true,
      printer_admission: 'approval',
      printer_custom_ca: false,
      theme: 'system',
      title: 'Prusa Connect',
      upgrades: true,
    });

  const waiting = () =>
    json(200, {
      items: [
        {
          code: 'K7M2-93QX',
          fingerprint: 'b1:7e:09:4c:a2:d5',
          model: 'COREONE',
          firmware: '6.3.0',
          serial: 'CZPX1024X004K12345',
        },
        {
          code: 'R4T8-11WZ',
          fingerprint: '5d:c0:e1:88:3f:20',
          model: 'MK4S',
          firmware: '6.2.1',
          serial: 'CZPX2024X004K67890',
        },
      ],
    });
</script>

<Story name="Nothing waiting">
  <AppAt
    path="/printers/add"
    overrides={{ 'GET /api/v1/ui': ui, [LIST]: () => json(200, { items: [] }) }}
  />
</Story>

<Story name="Pending approval">
  <AppAt
    path="/printers/add"
    overrides={{ 'GET /api/v1/ui': ui, [LIST]: waiting }}
  />
</Story>

<Story name="Loading">
  <AppAt
    path="/printers/add"
    overrides={{ 'GET /api/v1/ui': ui, [LIST]: pending }}
  />
</Story>

<Story name="Failed">
  <AppAt
    path="/printers/add"
    overrides={{ 'GET /api/v1/ui': ui, [LIST]: failed }}
  />
</Story>

<Story name="Refused">
  <AppAt
    path="/printers/add"
    overrides={{ 'GET /api/v1/ui': ui, [LIST]: refused }}
  />
</Story>

<!-- The story is opened at a loopback address, so the file names the
     server's own. -->
<Story name="Detected address">
  <AppAt
    path="/printers/add"
    overrides={{
      'GET /api/v1/ui': ui,
      [LIST]: () => json(200, { items: [] }),
      [ADDRESS]: () =>
        json(200, {
          source: 'automatic',
          hosts: [
            { address: '192.168.1.9', interface: 'eth0', kind: 'network' },
            { address: '10.0.0.4', interface: 'eth1', kind: 'network' },
          ],
          contained: false,
        }),
    }}
  />
</Story>

<Story name="Stale address">
  <AppAt
    path="/printers/add"
    overrides={{
      'GET /api/v1/ui': ui,
      [LIST]: () => json(200, { items: [] }),
      [ADDRESS]: () =>
        json(200, {
          address: 'http://192.168.1.50:8080',
          source: 'settings',
          hosts: [
            { address: '192.168.1.9', interface: 'eth0', kind: 'network' },
          ],
          contained: false,
        }),
    }}
  />
</Story>

<Story name="Reading the address">
  <AppAt
    path="/printers/add"
    overrides={{
      'GET /api/v1/ui': ui,
      [LIST]: () => json(200, { items: [] }),
      [ADDRESS]: pending,
    }}
  />
</Story>

<Story name="Address not readable">
  <AppAt
    path="/printers/add"
    overrides={{
      'GET /api/v1/ui': ui,
      [LIST]: () => json(200, { items: [] }),
      [ADDRESS]: failed,
    }}
  />
</Story>
