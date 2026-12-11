import { describe, expect, it } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { expectNoViolations } from '../../test/axe';
import PrinterGroupScreen from './printer-group-screen.svelte';
import {
  annexGivingOperator,
  fakeGroupsSource,
  groups,
  people,
  printers,
  readOnly,
  SUBJECT,
} from './printer-groups.fixtures';
import type { PrinterGroupsSource } from './types';

const memory = () => {
  const held = new Map<string, string>();

  return {
    read: (key: string) => held.get(key) ?? null,
    write: (key: string, value: string) => {
      held.set(key, value);
    },
  };
};

const showroom = groups[0];

const props = (
  source: PrinterGroupsSource = fakeGroupsSource(groups),
  group = showroom,
) => ({
  group,
  groups: source,
  printers,
  people,
  self: SUBJECT,
  groupsHref: '/settings/printer-groups',
  printerHref: (id: string) => `/printers/${id}`,
  store: memory(),
});

describe('PrinterGroupScreen', () => {
  it('lists the printers in the group and who holds which role', async () => {
    const { container } = await render(PrinterGroupScreen, { props: props() });

    await expect
      .element(page.getByRole('heading', { level: 1 }))
      .toHaveTextContent('Showroom');
    await expect
      .element(page.getByRole('link', { name: 'CoreOne DEMO-01' }))
      .toHaveAttribute('href', '/printers/p-core-one');
    expect(page.getByText('XL DEMO-03').query()).toBe(null);

    // The same row and the same role names as the printer's Access list.
    await expect
      .element(
        page.getByRole('combobox', {
          name: 'Role for intern@printfarm.example',
        }),
      )
      .toHaveTextContent('Operator');
    await expect
      .element(
        page.getByText('No effect while the organization role is Operator'),
      )
      .toBeVisible();

    await expectNoViolations(container);
  });

  it('offers Administrator, not Manager, for the top role', async () => {
    await render(PrinterGroupScreen, { props: props() });

    await page
      .getByRole('combobox', { name: 'Role for intern@printfarm.example' })
      .click();

    await expect
      .element(page.getByRole('option', { name: 'Administrator' }))
      .toBeVisible();
    expect(page.getByRole('option', { name: 'Manager' }).query()).toBe(null);
  });

  it('takes a person off the group with their access switch', async () => {
    const roles: string[] = [];
    await render(PrinterGroupScreen, {
      props: props(
        fakeGroupsSource(groups, {
          setRole: (id, subject, role) => {
            roles.push(`${id} ${subject} ${role ?? 'none'}`);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page
      .getByRole('switch', { name: 'Access for intern@printfarm.example' })
      .click();

    expect(roles).toEqual(['g-showroom user:intern none']);
  });

  it('adds a person with the role picked in the same dialog', async () => {
    const roles: string[] = [];
    await render(PrinterGroupScreen, {
      props: props(
        fakeGroupsSource(groups, {
          setRole: (id, subject, role) => {
            roles.push(`${id} ${subject} ${role ?? 'none'}`);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page.getByRole('button', { name: 'Add person' }).click();
    const add = page.getByRole('dialog');
    await expect
      .element(add.getByRole('button', { name: 'Add' }))
      .toBeDisabled();
    // Nobody is given anything until the person and the role are both picked.
    expect(roles).toEqual([]);

    await add.getByRole('combobox', { name: 'Person' }).click();
    // The lists open in the top layer, outside the dialog.
    await page
      .getByRole('option', { name: 'jana@printfarm.example · Jana Dvořáková' })
      .click();
    await add.getByRole('combobox', { name: 'Role' }).click();
    await page.getByRole('option', { name: 'Viewer' }).click();
    await add.getByRole('button', { name: 'Add' }).click();

    expect(roles).toEqual(['g-showroom user:jana viewer']);
  });

  it('adds the printers ticked in the dialog, from a list it searches', async () => {
    const added: string[][] = [];
    await render(PrinterGroupScreen, {
      props: props(
        fakeGroupsSource(groups, {
          add: (id, ids) => {
            added.push([id, ...ids]);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page.getByRole('button', { name: 'Add printers' }).click();
    const add = page.getByRole('dialog');
    // Only the printer not in the group yet is offered.
    expect(add.getByRole('checkbox').all()).toHaveLength(1);
    await userEvent.fill(
      add.getByRole('searchbox', { name: 'Search printers' }),
      'xl',
    );
    await add.getByRole('checkbox', { name: 'XL DEMO-03' }).click();
    await add.getByRole('button', { name: 'Add 1 printer' }).click();

    expect(added).toEqual([['g-showroom', 'p-xl']]);
  });

  it('takes a printer out of the group', async () => {
    const placed: string[] = [];
    await render(PrinterGroupScreen, {
      props: props(
        fakeGroupsSource(groups, {
          place: (id, deviceId, inside) => {
            placed.push(`${id} ${deviceId} ${String(inside)}`);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page
      .getByRole('button', { name: 'Remove MK4S DEMO-02 from this group' })
      .click();

    expect(placed).toEqual(['g-showroom p-mk4s false']);
  });

  it('shows a reader who does not administer the group its printers and nothing to change', async () => {
    await render(PrinterGroupScreen, {
      props: props(fakeGroupsSource(readOnly), readOnly[0]),
    });

    await expect.element(page.getByText('CoreOne DEMO-01')).toBeVisible();
    expect(page.getByRole('button', { name: 'Add printers' }).query()).toBe(
      null,
    );
    expect(page.getByRole('heading', { name: 'People' }).query()).toBe(null);
  });

  it('lets the org admin pick the role new people get on the default group', async () => {
    const set: string[] = [];
    const annex = groups[1];
    const { container } = await render(PrinterGroupScreen, {
      props: props(
        fakeGroupsSource(groups, {
          setNewPersonRole: (id, role) => {
            set.push(`${id} ${role}`);

            return Promise.resolve();
          },
        }),
        annex,
      ),
    });

    const pick = page.getByRole('combobox', { name: 'New people join as' });
    await expect.element(pick).toHaveTextContent('No role');
    await expectNoViolations(container);

    await pick.click();
    await page.getByRole('option', { name: 'Operator' }).click();

    expect(set).toEqual(['g-annex operator']);
  });

  it('offers the new people role on the default group only, and only to the org admin', async () => {
    const { rerender } = await render(PrinterGroupScreen, { props: props() });
    await expect
      .element(page.getByRole('heading', { level: 1 }))
      .toHaveTextContent('Showroom');
    expect(page.getByRole('heading', { name: 'New people' }).query()).toBe(
      null,
    );

    const annex = { ...annexGivingOperator, manage: false };
    await rerender(props(fakeGroupsSource([annex]), annex));
    await expect
      .element(page.getByRole('heading', { level: 1 }))
      .toHaveTextContent('Annex');
    expect(page.getByRole('heading', { name: 'New people' }).query()).toBe(
      null,
    );
  });

  it('says so when there is no such group', async () => {
    await render(PrinterGroupScreen, {
      props: { ...props(), group: undefined },
    });

    await expect
      .element(page.getByRole('heading', { level: 1, name: 'No such group' }))
      .toBeVisible();
  });
});
