import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import type { PrinterGroup } from '../../../data';
import { expectNoViolations } from '../../../test/axe';
import PrinterGroupsBlock from './printer-groups.svelte';
import type { PrinterGroupsPort } from './types';

const PRINTER = 'p1';

const group = (
  id: string,
  name: string,
  devices: string[],
  administer = true,
): PrinterGroup => ({
  id,
  name,
  devices,
  administer,
  default: false,
  manage: administer,
  new_person_role: 'none',
  new_person_group: '',
});

const port = (
  items: PrinterGroup[],
): PrinterGroupsPort & { placed: string[] } => {
  const placed: string[] = [];

  return {
    placed,
    items,
    loaded: true,
    error: undefined,
    writing: false,
    groupsOf: (id) => items.filter((one) => one.devices?.includes(id)),
    place: (id, deviceId, inside) => {
      placed.push(`${id} ${deviceId} ${String(inside)}`);

      return Promise.resolve();
    },
  };
};

const items = (): PrinterGroup[] => [
  group('g-showroom', 'Showroom', [PRINTER]),
  group('g-annex', 'Annex', []),
  group('g-lab', 'Lab', [PRINTER], false),
];

describe('PrinterGroups block', () => {
  it('draws the groups the printer is in, and offers the others to an administrator', async () => {
    const groups = port(items());
    const { container } = await render(PrinterGroupsBlock, {
      props: { deviceId: PRINTER, groups, editable: true },
    });

    await expect.element(page.getByText('Showroom')).toBeVisible();
    await expect.element(page.getByText('Lab')).toBeVisible();
    // Only a group the reader administers can be left from here.
    await expect
      .element(
        page.getByRole('button', { name: 'Take this printer out of Showroom' }),
      )
      .toBeVisible();
    expect(
      page
        .getByRole('button', { name: 'Take this printer out of Lab' })
        .query(),
    ).toBe(null);

    await page.getByRole('combobox', { name: 'Add to a group' }).click();
    await page.getByRole('option', { name: 'Annex' }).click();
    await page
      .getByRole('button', { name: 'Take this printer out of Showroom' })
      .click();

    expect(groups.placed).toEqual(['g-annex p1 true', 'g-showroom p1 false']);
    await expectNoViolations(container);
  });

  it('only reads to somebody who does not administer the printer', async () => {
    await render(PrinterGroupsBlock, {
      props: { deviceId: PRINTER, groups: port(items()), editable: false },
    });

    await expect.element(page.getByText('Showroom')).toBeVisible();
    expect(page.getByRole('button').query()).toBe(null);
    expect(page.getByRole('combobox').query()).toBe(null);
  });

  it('says a printer is in no group', async () => {
    await render(PrinterGroupsBlock, {
      props: { deviceId: 'p9', groups: port([]), editable: false },
    });

    await expect
      .element(page.getByText('This printer is in no group.'))
      .toBeVisible();
  });
});
