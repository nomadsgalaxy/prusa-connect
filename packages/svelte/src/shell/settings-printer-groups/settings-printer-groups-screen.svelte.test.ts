import { describe, expect, it } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { expectNoViolations } from '../../test/axe';
import {
  denied,
  fakeGroupsSource,
  groups,
  managed,
  people,
} from './printer-groups.fixtures';
import SettingsPrinterGroupsScreen from './settings-printer-groups-screen.svelte';

const memory = () => {
  const held = new Map<string, string>();

  return {
    read: (key: string) => held.get(key) ?? null,
    write: (key: string, value: string) => {
      held.set(key, value);
    },
  };
};

const groupHref = (id: string): string => `/settings/printer-groups/${id}`;

const props = (source = fakeGroupsSource(groups)) => ({
  groups: source,
  people,
  groupHref,
  store: memory(),
});

describe('SettingsPrinterGroupsScreen', () => {
  it('lists each group with its counts and a link to its page', async () => {
    const { container } = await render(SettingsPrinterGroupsScreen, {
      props: props(),
    });

    await expect
      .element(page.getByRole('heading', { level: 2 }))
      .toHaveTextContent('Printer groups');
    await expect
      .element(page.getByRole('link', { name: 'Showroom' }).first())
      .toHaveAttribute('href', '/settings/printer-groups/g-showroom');
    // The test frame is narrow, so the listing draws its stacked rows.
    await expect.element(page.getByText('2 printers')).toBeVisible();
    await expect.element(page.getByText('2 people')).toBeVisible();
    await expect
      .element(page.getByText('Default', { exact: true }).last())
      .toBeVisible();
    // No checkbox per printer per group any more.
    expect(page.getByRole('checkbox').query()).toBe(null);

    await expectNoViolations(container);
  });

  it('keeps rename, the default and delete in the row menu, with delete last', async () => {
    await render(SettingsPrinterGroupsScreen, { props: props() });

    await page.getByRole('button', { name: /Showroom/ }).click();
    const items = page.getByRole('menuitem').all();
    expect(items.map((item) => item.element().textContent.trim())).toEqual([
      'Rename',
      'Make default',
      'Delete',
    ]);
  });

  it('offers the default no delete and words its way out as Remove as default', async () => {
    const cleared: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: props(
        fakeGroupsSource(groups, {
          clearDefault: (id) => {
            cleared.push(id);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page.getByRole('button', { name: /Annex/ }).click();
    await expect
      .element(page.getByRole('menuitem', { name: 'Delete' }))
      .toHaveAttribute('aria-disabled', 'true');
    await page.getByRole('menuitem', { name: 'Remove as default' }).click();

    expect(cleared).toEqual(['g-annex']);
  });

  it('makes a group the default, adopting the printers in no group only when asked', async () => {
    const chosen: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: props(
        fakeGroupsSource(groups, {
          setDefault: (id, adopt) => {
            chosen.push(`${id} ${String(adopt)}`);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page.getByRole('button', { name: /Showroom/ }).click();
    await page.getByRole('menuitem', { name: 'Make default' }).click();
    await page
      .getByRole('checkbox', {
        name: 'Also add every printer that is in no group now.',
      })
      .click();
    await page.getByRole('button', { name: 'Make default' }).click();

    expect(chosen).toEqual(['g-showroom true']);
  });

  it('says how many people a delete takes a role from', async () => {
    const removed: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: props(
        fakeGroupsSource(groups, {
          remove: (id) => {
            removed.push(id);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page.getByRole('button', { name: /Showroom/ }).click();
    await page.getByRole('menuitem', { name: 'Delete' }).click();
    // The intern operates through it; the workshop's Viewer is its org role's.
    await expect
      .element(page.getByText('1 person loses the role this group gives them.'))
      .toBeVisible();
    await page.getByRole('button', { name: 'Delete' }).click();

    expect(removed).toEqual(['g-showroom']);
  });

  it('offers a group manager no rename, default or delete', async () => {
    await render(SettingsPrinterGroupsScreen, {
      props: props(fakeGroupsSource(managed)),
    });

    await expect
      .element(page.getByRole('link', { name: 'Showroom' }).first())
      .toBeVisible();
    expect(page.getByRole('button', { name: /Showroom/ }).query()).toBe(null);
    expect(page.getByRole('button', { name: 'New group' }).query()).toBe(null);
  });

  it('narrows the groups to the search', async () => {
    await render(SettingsPrinterGroupsScreen, { props: props() });

    await userEvent.fill(
      page.getByRole('searchbox', { name: 'Search groups' }),
      'ann',
    );

    await expect
      .element(page.getByRole('link', { name: 'Annex' }).first())
      .toBeVisible();
    expect(page.getByRole('link', { name: 'Showroom' }).query()).toBe(null);
  });

  it('creates a group from the name typed', async () => {
    const created: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: props(
        fakeGroupsSource([], {
          create: (name) => {
            created.push(name);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page.getByRole('button', { name: 'New group' }).first().click();
    await userEvent.fill(page.getByRole('textbox', { name: 'Name' }), ' Lab ');
    await page.getByRole('button', { name: 'Save' }).click();

    expect(created).toEqual(['Lab']);
  });

  it('draws the refusal the registry carries when the groups could not be read', async () => {
    await render(SettingsPrinterGroupsScreen, {
      props: props(fakeGroupsSource([], { loaded: false, error: denied })),
    });

    await expect
      .element(
        page.getByText('The caller may not perform that action on that object'),
      )
      .toBeVisible();
    expect(page.getByRole('button', { name: 'New group' }).query()).toBe(null);
  });
});
