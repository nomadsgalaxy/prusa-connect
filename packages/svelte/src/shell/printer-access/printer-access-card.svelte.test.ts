import { describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { expectNoViolations } from '../../test/axe';
import { fakeListingStore } from '../../test/fakes';
import {
  fakeGrants,
  fakePeople,
  grantsOnPrinter,
  PRINTER,
  SUBJECT,
} from './access.fixtures';
import PrinterAccessCard from './printer-access-card.svelte';
import {
  groupsStore,
  readOnly,
} from '../settings-printer-groups/printer-groups.fixtures';

const ADMINISTER = ['observe', 'operate', 'configure', 'administer'];

const card = (
  grants = fakeGrants(grantsOnPrinter),
  extra: { self?: string; onOwned?: () => void; parent?: string } = {},
) =>
  render(PrinterAccessCard, {
    props: {
      deviceId: PRINTER,
      callerActions: ADMINISTER,
      people: fakePeople(),
      grants,
      self: SUBJECT,
      store: fakeListingStore(),
      ...extra,
    },
  });

const OWNER_HEADING = 'This printer has no owner';
const CLAIM = 'Make me the owner';

describe('PrinterAccessCard', () => {
  it('locks an organization administrator with the reason, not a dead switch', async () => {
    await card();

    await expect
      .element(page.getByText('jana@printfarm.example'))
      .toBeVisible();
    expect(
      page.getByRole('switch', { name: 'Access for Jana Dvořáková' }).query(),
    ).toBe(null);
    await expect
      .element(
        page
          .getByText(/Organization administrators reach every printer/)
          .first(),
      )
      .toBeVisible();
  });

  it('draws a blocked person off, with the role select waiting', async () => {
    await card();

    const access = page.getByRole('switch', {
      name: 'Access for Workshop shared account',
    });
    await expect.element(access).not.toBeChecked();
    await expect
      .element(
        page.getByRole('combobox', {
          name: 'Role for Workshop shared account',
        }),
      )
      .toBeDisabled();
  });

  it('asks for a block when access is turned off', async () => {
    const grants = fakeGrants(grantsOnPrinter);
    await card(grants);

    await page
      .getByRole('switch', { name: 'Access for intern@printfarm.example' })
      .click();

    expect(grants.asked).toEqual([`${PRINTER} user:intern off`]);
  });

  it('holds both controls while a change is in flight', async () => {
    await card(
      fakeGrants(grantsOnPrinter, {
        busy: (_device, subject) => subject === 'user:intern',
      }),
    );

    await expect
      .element(
        page.getByRole('switch', {
          name: 'Access for intern@printfarm.example',
        }),
      )
      .toBeDisabled();
    await expect
      .element(
        page.getByRole('combobox', {
          name: 'Role for intern@printfarm.example',
        }),
      )
      .toBeDisabled();
  });

  it('narrows the people by the search', async () => {
    await card();

    await page.getByRole('searchbox', { name: 'Search people' }).fill('intern');

    expect(page.getByText('jana@printfarm.example').query()).toBe(null);
    await expect
      .element(page.getByText('intern@printfarm.example'))
      .toBeVisible();
  });

  it('draws no card for a caller who may not list the people', async () => {
    await render(PrinterAccessCard, {
      props: {
        deviceId: PRINTER,
        callerActions: ADMINISTER,
        people: { ...fakePeople([]), loaded: false, error: new Error('403') },
        grants: fakeGrants({}),
        self: SUBJECT,
        store: fakeListingStore(),
      },
    });

    expect(page.getByRole('heading', { name: 'Access' }).query()).toBe(null);
  });

  // The test viewport is a phone's, 414px. Without the wrap the select and
  // the switch squeezed a username to four letters and an ellipsis.
  it('keeps the name readable on a phone by moving the controls under it', async () => {
    await card();

    const name = page.getByText('workshop@printfarm.example').element();
    expect(name.getBoundingClientRect().width).toBeGreaterThanOrEqual(150);
    expect(name.scrollWidth).toBeLessThanOrEqual(name.clientWidth);
  });

  it('offers an organization administrator the claim on a printer with no owner', async () => {
    const onOwned = vi.fn();
    const grants = fakeGrants(grantsOnPrinter);
    await card(grants, { onOwned });

    await expect.element(page.getByText(OWNER_HEADING)).toBeVisible();
    await page.getByRole('button', { name: CLAIM }).click();

    await vi.waitFor(() => {
      expect(onOwned).toHaveBeenCalledTimes(1);
    });
    expect(grants.asked).toEqual([`${PRINTER} ${SUBJECT} owner`]);
  });

  it('offers no claim when the printer has an owner', async () => {
    await card(fakeGrants({ ...grantsOnPrinter, 'user:jana': ['owner'] }));

    await expect
      .element(page.getByText('jana@printfarm.example'))
      .toBeVisible();
    expect(page.getByText(OWNER_HEADING).query()).toBe(null);
  });

  it('keeps the role of an administrator who owns the printer, said once', async () => {
    await card(fakeGrants({ ...grantsOnPrinter, 'user:jana': ['owner'] }));

    await expect.element(page.getByText('Owns this printer')).toBeVisible();
    const row = page
      .getByText('jana@printfarm.example')
      .element()
      .closest('[data-part="access-row"]');
    const text = row?.textContent ?? '';
    expect(text.split('Owns this printer')).toHaveLength(2);
    expect(text).toContain('Administrator');
  });

  it('offers no claim to a caller who is not an organization administrator', async () => {
    await card(fakeGrants(grantsOnPrinter), { self: 'user:workshop' });

    await expect
      .element(page.getByText('jana@printfarm.example'))
      .toBeVisible();
    expect(page.getByText(OWNER_HEADING).query()).toBe(null);
  });

  it('keeps the notice and skips the callback when the claim is refused', async () => {
    const onOwned = vi.fn();
    const claimOwnership = vi.fn(() => Promise.resolve(false));
    await card(fakeGrants(grantsOnPrinter, { claimOwnership }), { onOwned });

    await page.getByRole('button', { name: CLAIM }).click();

    await vi.waitFor(() => {
      expect(claimOwnership).toHaveBeenCalledTimes(1);
    });
    expect(onOwned).not.toHaveBeenCalled();
    await expect.element(page.getByText(OWNER_HEADING)).toBeVisible();
  });

  it('holds the claim button while the write is in flight', async () => {
    await card(
      fakeGrants(grantsOnPrinter, {
        busy: (_device, subject) => subject === SUBJECT,
      }),
    );

    await expect
      .element(page.getByRole('button', { name: CLAIM }))
      .toBeDisabled();
  });

  it('says a role comes through a printer group, where the group gives more', async () => {
    const groups = groupsStore();
    await groups.load();
    await render(PrinterAccessCard, {
      props: {
        deviceId: PRINTER,
        callerActions: ADMINISTER,
        people: fakePeople(),
        grants: fakeGrants({}),
        self: SUBJECT,
        store: fakeListingStore(),
        groups,
      },
    });

    // The intern is an organization viewer and operates the showroom.
    await expect
      .element(page.getByText('Operator · through Showroom'))
      .toBeVisible();
    // The workshop's Viewer there adds nothing to its organization Operator.
    expect(page.getByText('Viewer · through Showroom').query()).toBe(null);
  });

  it('names the groups whose roles the reader may not see', async () => {
    const groups = groupsStore(readOnly);
    await groups.load();
    await render(PrinterAccessCard, {
      props: {
        deviceId: PRINTER,
        callerActions: ADMINISTER,
        people: fakePeople(),
        grants: fakeGrants({}),
        self: SUBJECT,
        store: fakeListingStore(),
        groups,
      },
    });

    await expect
      .element(
        page.getByText(
          'This printer is in Showroom. A role given on a group you do not manage is not shown here.',
        ),
      )
      .toBeVisible();
  });

  it('passes axe', async () => {
    const { container } = await card();

    await expectNoViolations(container);
  });

  describe('control from the server above', () => {
    const PARENT_CONTROL =
      'Allow control from the servers above (brno and every server above it)';

    it('is not offered without a server above', async () => {
      await card();

      await expect
        .element(page.getByText('jana@printfarm.example'))
        .toBeVisible();
      expect(page.getByRole('switch', { name: PARENT_CONTROL }).query()).toBe(
        null,
      );
    });

    it('is off by default and turns on for the server directly above', async () => {
      const grants = fakeGrants(grantsOnPrinter);
      await card(grants, { parent: 'brno' });

      const control = page.getByRole('switch', { name: PARENT_CONTROL });
      await expect.element(control).not.toBeChecked();
      await control.click();

      expect(grants.asked).toEqual([`${PRINTER} node:brno control on`]);
    });

    it('reads the operator grant written for the server above', async () => {
      const grants = fakeGrants({
        ...grantsOnPrinter,
        'node:brno': ['operator'],
      });
      await card(grants, { parent: 'brno' });

      const control = page.getByRole('switch', { name: PARENT_CONTROL });
      await expect.element(control).toBeChecked();
      await control.click();

      expect(grants.asked).toEqual([`${PRINTER} node:brno control off`]);
    });
  });
});
