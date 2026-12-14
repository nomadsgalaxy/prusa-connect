<!--
  The printer address section of the network room, one story per state the
  server can hold it in. The server's refusal is drawn under the form, as the
  Refused story shows.
-->
<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import PrinterAddressSection from './printer-address-section.svelte';
  import type { PrinterAddressSource } from './types';

  const { Story } = defineMeta({
    title: 'Parts/Screen components/Settings Network/Printer Address',
    component: PrinterAddressSection,
  });

  const lan = new URL('http://192.168.1.9:8080/settings/server/network');
  const loopback = new URL('http://localhost:8080/settings/server/network');

  const hosts: NonNullable<PrinterAddressSource['state']>['hosts'] = [
    {
      address: '192.168.1.9',
      interface: 'eth0',
      kind: 'network',
      origin: 'http://192.168.1.9:8080',
    },
    {
      address: '10.0.0.4',
      interface: 'wlan0',
      kind: 'network',
      origin: 'http://10.0.0.4:8080',
    },
    {
      address: '172.17.0.1',
      interface: 'docker0',
      kind: 'virtual',
      origin: 'http://172.17.0.1:8080',
    },
    {
      address: '100.64.0.7',
      interface: 'tailscale0',
      kind: 'tunnel',
      origin: 'http://100.64.0.7:8080',
    },
  ];

  const sourceOf = (
    over: Partial<NonNullable<PrinterAddressSource['state']>> = {},
    rest: Partial<PrinterAddressSource> = {},
  ): PrinterAddressSource => ({
    state: { source: 'automatic', hosts, contained: false, ...over },
    loaded: true,
    saving: false,
    error: undefined,
    set: () => Promise.resolve(true),
    ...rest,
  });
</script>

<Story name="Follows The Server" asChild>
  <PrinterAddressSection source={sourceOf()} page={lan} />
</Story>

<Story name="Follows The Server From A Loopback Page" asChild>
  <PrinterAddressSection source={sourceOf()} page={loopback} />
</Story>

<Story name="Fixed To A Network Address" asChild>
  <PrinterAddressSection
    source={sourceOf({ address: 'http://10.0.0.4:8080', source: 'settings' })}
    page={lan}
  />
</Story>

<Story name="Fixed To A Hidden Address" asChild>
  <PrinterAddressSection
    source={sourceOf({
      address: 'http://172.17.0.1:8080',
      source: 'settings',
    })}
    page={lan}
  />
</Story>

<Story name="Other Address" asChild>
  <PrinterAddressSection
    source={sourceOf({
      address: 'http://192.168.1.50:8080',
      source: 'settings',
    })}
    page={lan}
  />
</Story>

<Story name="Only Network Addresses" asChild>
  <PrinterAddressSection
    source={sourceOf({ hosts: hosts.slice(0, 2) })}
    page={lan}
  />
</Story>

<Story name="Written By The Setup Wizard" asChild>
  <PrinterAddressSection
    source={sourceOf({ address: 'http://192.168.1.9:8080', source: 'setup' })}
    page={lan}
  />
</Story>

<Story name="Set In The Configuration File" asChild>
  <PrinterAddressSection
    source={sourceOf({
      address: 'https://printers.example.com',
      source: 'operator_file',
    })}
    page={lan}
  />
</Story>

<Story name="Nothing To Offer In A Container" asChild>
  <PrinterAddressSection
    source={sourceOf({
      hosts: [],
      contained: true,
    })}
    page={loopback}
  />
</Story>

<Story name="Saving" asChild>
  <PrinterAddressSection
    source={sourceOf(
      { address: 'http://10.0.0.4:8080', source: 'settings' },
      { saving: true },
    )}
    page={lan}
  />
</Story>

<Story name="Still Reading" asChild>
  <PrinterAddressSection
    source={sourceOf({}, { state: undefined, loaded: false })}
    page={lan}
  />
</Story>

<Story name="Refused" asChild>
  <PrinterAddressSection
    source={sourceOf(
      {},
      {
        error: {
          code: 'core.auth/ACCESS_DENIED',
          status: 403,
          params: {},
          message:
            'this caller holds no admin role on the organization, so it may not store the address for printers',
          traceId: undefined,
        },
      },
    )}
    page={lan}
  />
</Story>
