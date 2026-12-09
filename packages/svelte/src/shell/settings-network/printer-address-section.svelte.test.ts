import { describe, expect, it } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { PrinterAddressStore } from '../../data';
import type { PrinterAddressState } from '../../data';
import {
  StubApiError,
  stubPrinterAddress,
  type HeldPrinterAddress,
} from '../../data/stubs';
import { expectNoViolations } from '../../test/axe';
import PrinterAddressSection from './printer-address-section.svelte';

type Host = PrinterAddressState['hosts'][number];

/** A row the server listens at, so it carries the origin a printer dials. */
const host = (
  address: string,
  name: string,
  kind: Host['kind'],
  origin = `http://${address}:8080`,
): Host => ({ address, interface: name, kind, origin });

const AUTOMATIC: PrinterAddressState = {
  source: 'automatic',
  hosts: [
    host('192.168.1.9', 'eth0', 'network'),
    host('10.0.0.4', 'wlan0', 'network'),
    host('172.17.0.1', 'docker0', 'virtual'),
    host('100.64.0.7', 'tailscale0', 'tunnel'),
  ],
  contained: false,
};

const LAN = new URL('http://192.168.1.9:8080/settings/server/network');
const LOOPBACK = new URL('http://localhost:8080/settings/server/network');

/** The real store over a fake client, so the section is tested with what ships. */
const storeOver = (
  state: PrinterAddressState = AUTOMATIC,
): { store: PrinterAddressStore; server: HeldPrinterAddress } => {
  const { client, held } = stubPrinterAddress(state);

  return { store: new PrinterAddressStore(client), server: held };
};

const stored = (
  address: string,
  source: PrinterAddressState['source'] = 'settings',
): PrinterAddressState => ({ ...AUTOMATIC, address, source });

const open = async (
  state: PrinterAddressState = AUTOMATIC,
  url: URL = LAN,
): Promise<HeldPrinterAddress> => {
  const { store, server } = storeOver(state);
  await store.load();
  await render(PrinterAddressSection, { props: { source: store, page: url } });

  return server;
};

const radio = (name: RegExp | string) => page.getByRole('radio', { name });
const other = () => page.getByRole('textbox', { name: 'Other address' });
const save = () => page.getByRole('button', { name: 'Save' });

describe('PrinterAddressSection', () => {
  it('waits for the server before it draws the choices', async () => {
    const { store } = storeOver();

    await render(PrinterAddressSection, {
      props: { source: store, page: LAN },
    });

    await expect
      .element(page.getByLabelText('Reading the address for printers'))
      .toHaveAttribute('aria-busy', 'true');
    await expect.element(radio('Automatic')).not.toBeInTheDocument();
  });

  it('selects Automatic, recommended, with the address it follows now', async () => {
    await open();

    await expect.element(radio(/^Automatic/)).toBeChecked();
    await expect.element(page.getByText('Recommended')).toBeVisible();
    await expect
      .element(page.getByText('Follows this server. Now 192.168.1.9:8080'))
      .toBeVisible();
    await expect.element(save()).toBeDisabled();
  });

  it('follows the server from a loopback page through the first address it holds', async () => {
    await open(AUTOMATIC, LOOPBACK);

    await expect
      .element(page.getByText('Follows this server. Now 192.168.1.9:8080'))
      .toBeVisible();
  });

  it('says there is no address to offer from a container behind a loopback page', async () => {
    await open({ ...AUTOMATIC, hosts: [], contained: true }, LOOPBACK);

    await expect
      .element(page.getByText(/No address found that printers can reach/))
      .toBeVisible();
  });

  it('lists one row per network address with its interface and what fixed means', async () => {
    await open({
      ...AUTOMATIC,
      hosts: [
        ...AUTOMATIC.hosts,
        { address: '10.9.9.9', interface: 'eth9', kind: 'network' },
      ],
    });

    await expect.element(radio('http://192.168.1.9:8080')).not.toBeChecked();
    await expect.element(radio('http://10.0.0.4:8080')).toBeVisible();
    await expect.element(page.getByText('eth0')).toBeVisible();
    await expect.element(page.getByText('wlan0')).toBeVisible();
    await expect
      .element(page.getByText(/Fixed\. Stays even if/).first())
      .toBeVisible();
    await expect.element(radio('http://10.9.9.9:8080')).not.toBeInTheDocument();
  });

  it('keeps virtual and tunnel addresses hidden until the disclosure is opened', async () => {
    await open();

    await expect
      .element(radio('http://172.17.0.1:8080'))
      .not.toBeInTheDocument();
    await expect
      .element(radio('http://100.64.0.7:8080'))
      .not.toBeInTheDocument();

    await userEvent.click(
      page.getByRole('button', {
        name: '2 more addresses (Docker or VM, VPN)',
      }),
    );

    await expect.element(radio('http://172.17.0.1:8080')).toBeVisible();
    await expect.element(page.getByText('docker0')).toBeVisible();
    await expect.element(radio('http://100.64.0.7:8080')).toBeVisible();
  });

  it('draws no disclosure when every address is a network one', async () => {
    await open({ ...AUTOMATIC, hosts: AUTOMATIC.hosts.slice(0, 2) });

    expect(page.getByText(/more address/).query()).toBe(null);
  });

  it('preselects the row a stored address matches, and opens the disclosure for a hidden one', async () => {
    await open(stored('http://172.17.0.1:8080'));

    await expect.element(radio('http://172.17.0.1:8080')).toBeChecked();
    await expect.element(save()).toBeDisabled();
  });

  it('preselects Other with the value for an address the server does not hold', async () => {
    await open(stored('http://192.168.1.50:8080'));

    await expect.element(radio('Other address')).toBeChecked();
    await expect.element(other()).toHaveValue('http://192.168.1.50:8080');
    await expect.element(save()).toBeDisabled();
  });

  it('says an address from the setup wizard was set there', async () => {
    await open(stored('http://192.168.1.50:8080', 'setup'));

    await expect
      .element(page.getByText('Set by the setup wizard.'))
      .toBeVisible();
  });

  it('says nothing about the source of an address stored in the settings', async () => {
    await open(stored('http://192.168.1.50:8080'));

    expect(page.getByText(/Set by|Set in/).query()).toBe(null);
  });

  it('stores the origin of a network row and keeps it selected', async () => {
    const server = await open();

    await userEvent.click(radio('http://10.0.0.4:8080'));
    await expect.element(save()).toBeEnabled();
    expect(server.written).toEqual([]);
    await userEvent.click(save());

    await expect.poll(() => server.written).toEqual(['http://10.0.0.4:8080']);
    await expect.element(radio('http://10.0.0.4:8080')).toBeChecked();
    await expect.element(save()).toBeDisabled();
  });

  it('stores the origin the server built for a row when the page is reached through a proxy', async () => {
    const server = await open(
      {
        ...AUTOMATIC,
        hosts: [
          host('192.168.1.60', 'eth0', 'network', 'https://192.168.1.60:8443'),
        ],
      },
      new URL('https://connect.example.com/settings/server/network'),
    );

    await expect
      .element(page.getByText('https://192.168.1.60:8443'))
      .toBeVisible();
    await userEvent.click(radio('https://192.168.1.60:8443'));
    await userEvent.click(save());

    await expect
      .poll(() => server.written)
      .toEqual(['https://192.168.1.60:8443']);
    await expect.element(radio('https://192.168.1.60:8443')).toBeChecked();
  });

  // The address the server finds on its own is a choice a person may still
  // want to pin, so a row stores itself even when it equals Automatic.
  it('stores the row that equals the automatic address as a fixed one', async () => {
    const server = await open();

    await userEvent.click(radio('http://192.168.1.9:8080'));
    await userEvent.click(save());

    await expect
      .poll(() => server.written)
      .toEqual(['http://192.168.1.9:8080']);
    await expect.element(radio('http://192.168.1.9:8080')).toBeChecked();
  });

  it('stores an empty address for Automatic', async () => {
    const server = await open(stored('http://192.168.1.50:8080'));

    await userEvent.click(radio(/^Automatic/));
    await userEvent.click(save());

    await expect.poll(() => server.written).toEqual(['']);
    await expect.element(radio(/^Automatic/)).toBeChecked();
  });

  it('keeps Save disabled until the selection differs from what is stored', async () => {
    await open(stored('http://10.0.0.4:8080'));

    await expect.element(radio('http://10.0.0.4:8080')).toBeChecked();
    await expect.element(save()).toBeDisabled();

    await userEvent.click(radio('http://192.168.1.9:8080'));
    await expect.element(save()).toBeEnabled();

    await userEvent.click(radio('http://10.0.0.4:8080'));
    await expect.element(save()).toBeDisabled();
  });

  it('stores the typed address, trimmed, and keeps it in the field', async () => {
    const server = await open();

    await userEvent.fill(other(), ' https://print.example.net ');
    await expect.element(radio('Other address')).toBeChecked();
    await userEvent.click(save());

    await expect
      .poll(() => server.written)
      .toEqual(['https://print.example.net']);
    await expect.element(other()).toHaveValue('https://print.example.net');
  });

  it('holds Save for Other until an address is typed', async () => {
    await open(stored('http://192.168.1.50:8080'));

    await userEvent.fill(other(), '');

    await expect.element(save()).toBeDisabled();
  });

  it('refuses a name a printer cuts short before it asks the server', async () => {
    const server = await open();

    await userEvent.fill(other(), 'http://a-very-long-host-name.example');

    await expect
      .element(
        page.getByText(
          'Too long for a printer (max 20 characters). Use the IP address.',
        ),
      )
      .toBeVisible();
    await expect.element(save()).toBeDisabled();
    expect(server.written).toEqual([]);
  });

  it('holds the choices while a change is on its way', async () => {
    let finish: (state: PrinterAddressState) => void = () => undefined;
    const store = new PrinterAddressStore({
      getPrinterAddress: () => Promise.resolve(AUTOMATIC),
      setPrinterAddress: () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    });
    await store.load();
    await render(PrinterAddressSection, {
      props: { source: store, page: LAN },
    });

    await userEvent.click(radio('http://10.0.0.4:8080'));
    await userEvent.click(save());

    await expect.element(save()).toBeDisabled();
    await expect.element(radio('http://192.168.1.9:8080')).toBeDisabled();

    finish(stored('http://10.0.0.4:8080'));
    await expect.element(radio('http://10.0.0.4:8080')).toBeChecked();
    await expect.element(save()).toBeDisabled();
  });

  it('shows the server refusal by its code and keeps the selection', async () => {
    const server = await open();
    server.refusal = new StubApiError('core.authz/ACCESS_DENIED');

    await userEvent.click(radio('http://10.0.0.4:8080'));
    await userEvent.click(save());

    await expect
      .element(page.getByText('core.authz/ACCESS_DENIED'))
      .toBeVisible();
    await expect.element(radio('http://10.0.0.4:8080')).toBeChecked();
    await expect.element(save()).toBeEnabled();
  });

  it('is read-only and names the key when the configuration file sets it', async () => {
    const server = await open(
      stored('https://printers.example.com', 'operator_file'),
    );

    await expect.element(radio('Other address')).toBeChecked();
    await expect.element(radio('Other address')).toBeDisabled();
    await expect.element(radio('http://10.0.0.4:8080')).toBeDisabled();
    await expect.element(other()).toBeDisabled();
    await expect.element(other()).toHaveValue('https://printers.example.com');
    await expect
      .element(page.getByText(/core\.frontend\.printer_address/))
      .toBeVisible();
    expect(page.getByRole('button', { name: 'Save' }).query()).toBe(null);
    expect(server.written).toEqual([]);
  });

  it('has nothing axe refuses', async () => {
    const { store } = storeOver(stored('http://192.168.1.50:8080'));
    await store.load();

    const { container } = await render(PrinterAddressSection, {
      props: { source: store, page: LAN },
    });
    await expect.element(radio('Other address')).toBeVisible();

    await expectNoViolations(container);
  });
});
