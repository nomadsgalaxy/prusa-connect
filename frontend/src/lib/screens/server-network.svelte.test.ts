// The Network tab of the Server room: the switch that hides this server from
// slicers and apps on its network, sent to the core and drawn from the core's
// answer.
import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { appContext } from '../../test/app-context';
import { json, problem, type Routes } from '../../test/stub';
import { PATHS } from '../routes';
import Server from './server.svelte';

const visible = { hidden: false, announcement: 'announcing' };
const timeOff = { enabled: false, state: 'off', port: 123 };
const noOrigins = { items: [], version: '1' };
const follows = {
  source: 'automatic',
  hosts: [
    {
      address: '192.168.1.9',
      interface: 'eth0',
      kind: 'network',
      origin: 'http://192.168.1.9:8080',
    },
  ],
  contained: false,
};

describe('the Network tab of the Server room', () => {
  it('hides the server when the switch is turned on', async () => {
    const sent: (string | undefined)[] = [];
    const routes: Routes = {
      'GET /api/v1/discovery/visibility': json(200, visible),
      'GET /api/v1/time-server': json(200, timeOff),
      'GET /api/v1/allowed-origins': json(200, noOrigins),
      'GET /api/v1/printer-address': json(200, follows),
      'PUT /api/v1/discovery/visibility': (call) => {
        sent.push(call.body);

        return json(200, { hidden: true, announcement: 'hidden' });
      },
    };

    await render(Server, {
      props: { ctx: appContext(routes, { path: PATHS.settingsServerNetwork }) },
    });

    const control = page.getByRole('switch', { name: 'Hide this server' });
    await expect.element(control).toHaveAttribute('aria-checked', 'false');

    await control.click();

    await expect.element(control).toHaveAttribute('aria-checked', 'true');
    expect(sent).toEqual([JSON.stringify({ hidden: true })]);
  });

  // A viewer reads the setting and the core refuses the change.
  it('leaves the switch off when the core refuses the change', async () => {
    const routes: Routes = {
      'GET /api/v1/discovery/visibility': json(200, visible),
      'GET /api/v1/time-server': json(200, timeOff),
      'GET /api/v1/allowed-origins': json(200, noOrigins),
      'GET /api/v1/printer-address': json(200, follows),
      'PUT /api/v1/discovery/visibility': problem(
        403,
        'core.auth/ACCESS_DENIED',
      ),
    };

    await render(Server, {
      props: { ctx: appContext(routes, { path: PATHS.settingsServerNetwork }) },
    });

    const control = page.getByRole('switch', { name: 'Hide this server' });
    await control.click();

    await expect.element(page.getByRole('alert')).toBeVisible();
    await expect.element(control).toHaveAttribute('aria-checked', 'false');
  });

  it('starts the time server when its switch is turned on', async () => {
    const sent: (string | undefined)[] = [];
    const routes: Routes = {
      'GET /api/v1/discovery/visibility': json(200, visible),
      'GET /api/v1/time-server': json(200, timeOff),
      'GET /api/v1/allowed-origins': json(200, noOrigins),
      'GET /api/v1/printer-address': json(200, follows),
      'PUT /api/v1/time-server': (call) => {
        sent.push(call.body);

        return json(200, { enabled: true, state: 'serving', port: 123 });
      },
    };

    await render(Server, {
      props: { ctx: appContext(routes, { path: PATHS.settingsServerNetwork }) },
    });

    const control = page.getByRole('switch', {
      name: 'Answer the time on this network',
    });
    await expect.element(control).toHaveAttribute('aria-checked', 'false');

    await control.click();

    await expect.element(control).toHaveAttribute('aria-checked', 'true');
    expect(sent).toEqual([JSON.stringify({ enabled: true })]);
  });

  it('adds a site to the pages that may call this server', async () => {
    const sent: (string | undefined)[] = [];
    const fenced: (string | undefined)[] = [];
    const extension = {
      origin: 'https://slicer.example',
      source: 'extension',
      extension: 'com.github.acme.slicer',
      title: 'Web slicer',
    };
    const routes: Routes = {
      'GET /api/v1/discovery/visibility': json(200, visible),
      'GET /api/v1/time-server': json(200, timeOff),
      'GET /api/v1/allowed-origins': json(200, {
        items: [extension],
        version: '1',
      }),
      'GET /api/v1/printer-address': json(200, follows),
      'PUT /api/v1/allowed-origins': (call) => {
        sent.push(call.body);
        fenced.push(call.ifMatch);

        return json(200, {
          items: [
            { origin: 'https://dashboard.example', source: 'settings' },
            extension,
          ],
          version: '2',
        });
      },
    };

    await render(Server, {
      props: { ctx: appContext(routes, { path: PATHS.settingsServerNetwork }) },
    });

    await expect
      .element(page.getByRole('link', { name: /The extension Web slicer/ }))
      .toHaveAttribute('href', '/settings/extensions/com.github.acme.slicer');

    await page
      .getByRole('textbox', { name: 'Address of the site' })
      .fill('https://dashboard.example');
    await page.getByRole('button', { name: 'Allow' }).click();

    await expect
      .element(
        page.getByRole('button', { name: 'Remove https://dashboard.example' }),
      )
      .toBeVisible();
    expect(sent).toEqual([
      JSON.stringify({ origins: ['https://dashboard.example'] }),
    ]);
    expect(fenced).toEqual(['"1"']);
  });

  it('stores the address printers dial, through the same store the add-printer page reads', async () => {
    const sent: (string | undefined)[] = [];
    const routes: Routes = {
      'GET /api/v1/discovery/visibility': json(200, visible),
      'GET /api/v1/time-server': json(200, timeOff),
      'GET /api/v1/allowed-origins': json(200, noOrigins),
      'GET /api/v1/printer-address': json(200, {
        source: 'automatic',
        hosts: [
          {
            address: '192.168.1.9',
            interface: 'eth0',
            kind: 'network',
            origin: 'http://192.168.1.9:8080',
          },
        ],
        contained: false,
      }),
      'PUT /api/v1/printer-address': (call) => {
        sent.push(call.body);

        return json(200, {
          address: 'https://print.example.net',
          source: 'settings',
          hosts: [
            {
              address: '192.168.1.9',
              interface: 'eth0',
              kind: 'network',
              origin: 'http://192.168.1.9:8080',
            },
          ],
          contained: false,
        });
      },
    };

    const ctx = appContext(routes, { path: PATHS.settingsServerNetwork });
    await render(Server, { props: { ctx } });

    const field = page.getByRole('textbox', { name: 'Other address' });
    await expect.element(field).toHaveValue('');
    await field.fill('https://print.example.net');
    await page.getByRole('button', { name: 'Save' }).click();

    // The server's answer is what the page draws, and the add-printer page
    // reads the same store.
    await expect.poll(() => ctx.printerAddress.state?.source).toBe('settings');
    expect(sent).toEqual([
      JSON.stringify({ address: 'https://print.example.net' }),
    ]);
    expect(ctx.printerAddress.state?.address).toBe('https://print.example.net');
  });

  it('shows the address from the configuration file and does not let it be changed', async () => {
    const routes: Routes = {
      'GET /api/v1/discovery/visibility': json(200, visible),
      'GET /api/v1/time-server': json(200, timeOff),
      'GET /api/v1/allowed-origins': json(200, noOrigins),
      'GET /api/v1/printer-address': json(200, {
        address: 'https://print.example.net',
        source: 'operator_file',
        hosts: [
          {
            address: '192.168.1.9',
            interface: 'eth0',
            kind: 'network',
            origin: 'http://192.168.1.9:8080',
          },
        ],
        contained: false,
      }),
    };

    await render(Server, {
      props: { ctx: appContext(routes, { path: PATHS.settingsServerNetwork }) },
    });

    await expect
      .element(page.getByText(/core\.frontend\.printer_address/))
      .toBeVisible();
    await expect
      .element(page.getByRole('textbox', { name: 'Other address' }))
      .toBeDisabled();
    expect(page.getByRole('button', { name: 'Save' }).query()).toBe(null);
  });
});
