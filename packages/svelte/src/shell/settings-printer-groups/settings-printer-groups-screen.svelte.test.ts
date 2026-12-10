import { describe, expect, it } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { expectNoViolations } from '../../test/axe';
import {
  denied,
  fakeGroupsSource,
  groups,
  people,
  printers,
  readOnly,
} from './printer-groups.fixtures';
import SettingsPrinterGroupsScreen from './settings-printer-groups-screen.svelte';

describe('SettingsPrinterGroupsScreen', () => {
  it('draws each group with its printers ticked and its people by role', async () => {
    const { container } = await render(SettingsPrinterGroupsScreen, {
      props: { groups: fakeGroupsSource(groups), printers, people },
    });

    await expect
      .element(page.getByRole('heading', { level: 2 }))
      .toHaveTextContent('Printer groups');
    await expect
      .element(page.getByRole('heading', { level: 3, name: 'Showroom' }))
      .toBeVisible();

    const window = page.getByRole('checkbox', { name: 'MK4 by the window' });
    await expect.element(window.first()).toBeChecked();
    await expect
      .element(
        page.getByRole('checkbox', { name: 'MINI in the workshop' }).first(),
      )
      .not.toBeChecked();

    await expect
      .element(
        page.getByRole('combobox', {
          name: 'Role of Jana Dvořáková on this group',
        }),
      )
      .toHaveTextContent('Operator');

    await expectNoViolations(container);
  });

  it('offers somebody who does not administer a group no control over it', async () => {
    await render(SettingsPrinterGroupsScreen, {
      props: { groups: fakeGroupsSource(readOnly), printers, people },
    });

    await expect
      .element(page.getByRole('heading', { level: 3, name: 'Showroom' }))
      .toBeVisible();
    await expect.element(page.getByText('MK4 by the window')).toBeVisible();
    expect(page.getByText('XL five-tool').query()).toBe(null);
    expect(page.getByRole('checkbox').query()).toBe(null);
    expect(page.getByRole('button', { name: 'Rename' }).query()).toBe(null);
    expect(page.getByRole('heading', { name: 'People' }).query()).toBe(null);
  });

  it('puts a printer in a group when its box is ticked', async () => {
    const placed: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: {
        groups: fakeGroupsSource(groups, {
          place: (id, deviceId, inside) => {
            placed.push(`${id} ${deviceId} ${String(inside)}`);

            return Promise.resolve();
          },
        }),
        printers,
        people,
      },
    });

    await page
      .getByRole('checkbox', { name: 'MINI in the workshop' })
      .first()
      .click();

    expect(placed).toEqual(['g-showroom p-mini true']);
  });

  it('takes a person off a group', async () => {
    const roles: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: {
        groups: fakeGroupsSource(groups, {
          setRole: (id, subject, role) => {
            roles.push(`${id} ${subject} ${role ?? 'none'}`);

            return Promise.resolve();
          },
        }),
        printers,
        people,
      },
    });

    await page
      .getByRole('button', { name: 'Remove intern@printfarm.example' })
      .click();

    expect(roles).toEqual(['g-showroom user:intern none']);
  });

  it('creates a group from the name typed', async () => {
    const created: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: {
        groups: fakeGroupsSource([], {
          create: (name) => {
            created.push(name);

            return Promise.resolve();
          },
        }),
        printers,
        people,
      },
    });

    await page.getByRole('button', { name: 'New group' }).first().click();
    await userEvent.fill(page.getByRole('textbox', { name: 'Name' }), ' Lab ');
    await page.getByRole('button', { name: 'Save' }).click();

    expect(created).toEqual(['Lab']);
  });

  it('draws the refusal the registry carries when the groups could not be read', async () => {
    await render(SettingsPrinterGroupsScreen, {
      props: {
        groups: fakeGroupsSource([], { loaded: false, error: denied }),
        printers,
        people,
      },
    });

    await expect
      .element(
        page.getByText('The caller may not perform that action on that object'),
      )
      .toBeVisible();
    expect(page.getByRole('button', { name: 'New group' }).query()).toBe(null);
  });
});
