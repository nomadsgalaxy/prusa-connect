import { describe, expect, it } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { expectNoViolations } from '../../test/axe';
import {
  denied,
  fakeGroupsSource,
  fakeRulesSource,
  groups,
  managed,
  people,
} from './printer-groups.fixtures';
import SettingsPrinterGroupsScreen from './settings-printer-groups-screen.svelte';
import type { SignInRulesSource } from './types';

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

describe('SettingsPrinterGroupsScreen sign-in rules', () => {
  const withRules = (rules: SignInRulesSource) => ({ ...props(), rules });

  it('leaves the card out for a reader who may not read the rules', async () => {
    await render(SettingsPrinterGroupsScreen, {
      props: withRules(fakeRulesSource([], { loaded: false, error: denied })),
    });

    await expect
      .element(page.getByRole('heading', { name: 'Printer groups' }))
      .toBeVisible();
    expect(page.getByRole('heading', { name: 'Sign-in groups' }).query()).toBe(
      null,
    );
  });

  it('lists each rule with what it gives, the catch-all last', async () => {
    const { container } = await render(SettingsPrinterGroupsScreen, {
      props: withRules(fakeRulesSource()),
    });

    await expect
      .element(page.getByRole('heading', { name: 'Sign-in groups' }))
      .toBeVisible();
    // The table and the stacked rows are both drawn and one is hidden, so the
    // card's text is read rather than one element.
    const card = container.querySelector('[data-part="sign-in-rules"]');
    const text = card?.textContent ?? '';
    for (const line of [
      'Operator on Showroom',
      'Administrator of the organization',
      'Viewer on Annex',
    ])
      expect(text).toContain(line);
    expect(text.lastIndexOf('Everyone else')).toBeGreaterThan(
      text.lastIndexOf('it-admins'),
    );
    // A claim is set, so nothing warns that the rules do nothing.
    expect(page.getByText("Sign-ins don't read groups yet").query()).toBe(null);

    await expectNoViolations(container);
  });

  it('says the rules do nothing while sign-ins read no groups', async () => {
    await render(SettingsPrinterGroupsScreen, {
      props: withRules(fakeRulesSource([], { reviews: [], groupsClaim: '' })),
    });

    await expect
      .element(page.getByText("Sign-ins don't read groups yet"))
      .toBeVisible();
    await expect
      .element(page.getByRole('heading', { name: 'No sign-in rules yet' }))
      .toBeVisible();
  });

  it('does not warn when an LDAP directory alone supplies the groups', async () => {
    await render(SettingsPrinterGroupsScreen, {
      props: withRules(
        fakeRulesSource(undefined, { groupsClaim: '', groupsFromLDAP: true }),
      ),
    });

    await expect
      .element(page.getByRole('heading', { name: 'Sign-in groups' }))
      .toBeVisible();
    expect(page.getByText("Sign-ins don't read groups yet").query()).toBe(null);
  });

  it('shows only the pending people and approves or rejects each by name', async () => {
    const decided: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: withRules(
        fakeRulesSource(undefined, {
          review: (review, approve) => {
            decided.push(`${review.principal} ${String(approve)}`);

            return Promise.resolve();
          },
        }),
      ),
    });

    await expect
      .element(page.getByRole('heading', { name: '1 person waits for you' }))
      .toBeVisible();
    await expect.element(page.getByText('Jana Dvořáková')).toBeVisible();
    // The intern was approved already, so is not asked about again.
    expect(page.getByRole('button', { name: 'Approve intern' }).query()).toBe(
      null,
    );

    await page.getByRole('button', { name: 'Approve Jana Dvořáková' }).click();
    await page.getByRole('button', { name: 'Reject Jana Dvořáková' }).click();

    expect(decided).toEqual(['jana true', 'jana false']);
  });

  it('revokes a person an admin approved, and approves one rejected', async () => {
    const decided: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: withRules(
        fakeRulesSource(undefined, {
          reviews: [
            { principal: 'intern', rule_id: 'r-farm', state: 'approved' },
            { principal: 'jana', rule_id: 'r-farm', state: 'rejected' },
          ],
          review: (review, approve) => {
            decided.push(`${review.principal} ${String(approve)}`);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page.getByRole('button', { name: '2 people decided' }).click();
    await page
      .getByRole('button', { name: 'Revoke intern@printfarm.example' })
      .click();
    await page.getByRole('button', { name: 'Approve Jana Dvořáková' }).click();

    expect(decided).toEqual(['intern false', 'jana true']);
  });

  it('turns a rule automatic from its switch', async () => {
    const turned: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: withRules(
        fakeRulesSource(undefined, {
          setAuto: (id, auto) => {
            turned.push(`${id} ${String(auto)}`);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page
      .getByRole('switch', {
        name: 'Give the role for farm-operators without review',
      })
      .click();

    expect(turned).toEqual(['r-farm true']);
  });

  it('writes a new rule from the dialog, reviewed unless asked', async () => {
    const drafts: unknown[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: withRules(
        fakeRulesSource(undefined, {
          create: (draft) => {
            drafts.push(draft);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page.getByRole('button', { name: 'New rule' }).click();
    const add = page.getByRole('button', { name: 'Add rule' });
    await userEvent.fill(
      page.getByRole('textbox', { name: 'Group at the identity provider' }),
      'lab',
    );
    const box = page.getByRole('textbox', {
      name: 'Group at the identity provider',
    });
    await expect.element(box).toHaveValue('lab');
    // A role on a group needs the group.
    await expect.element(add).toBeDisabled();
    await page.getByRole('combobox', { name: 'Printer group' }).click();
    await page.getByRole('option', { name: 'Showroom' }).click();
    await expect.element(box).toHaveValue('lab');
    await add.click();

    expect(drafts).toEqual([
      {
        idpGroup: 'lab',
        role: 'viewer',
        deviceGroup: 'g-showroom',
        auto: false,
      },
    ]);
  });

  it('asks before deleting a rule', async () => {
    const removed: string[] = [];
    await render(SettingsPrinterGroupsScreen, {
      props: withRules(
        fakeRulesSource(undefined, {
          remove: (id) => {
            removed.push(id);

            return Promise.resolve();
          },
        }),
      ),
    });

    await page
      .getByRole('button', { name: 'Delete the rule for Everyone else' })
      .click();
    await expect
      .element(
        page.getByText('Everyone who got a role from this rule loses it.', {
          exact: false,
        }),
      )
      .toBeVisible();
    await page.getByRole('button', { name: 'Delete', exact: true }).click();

    expect(removed).toEqual(['r-rest']);
  });
});
