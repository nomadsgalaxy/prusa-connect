<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import { failed, pending, refused } from '../../../test/story/api';
  import AppAt from '../../../test/story/app-at.svelte';
  import { json } from '../../test/stub';

  const { Story } = defineMeta({
    title: 'Screens/Settings/Printer Groups/Printer group',
  });

  const PATH = '/settings/printer-groups/g-showroom';
  const LIST = 'GET /api/v1/device-groups';
  const ROLES = 'GET /api/v1/grants/device_group/g-showroom';
  const ACCOUNTS = 'GET /api/v1/auth/accounts';

  const showroom = (administer: boolean) => ({
    id: 'g-showroom',
    name: 'Showroom',
    devices: [],
    administer,
    default: false,
    manage: administer,
  });

  const groups =
    (...items: ReturnType<typeof showroom>[]) =>
    () =>
      json(200, { items });
</script>

<!--
  States the screen branches on: a group with someone holding a role on it, a
  group the reader only sees, the groups loading, failing and refused, and a group that
  is not there. Adding printers or people opens dialogs and is skipped.
-->

<Story name="Populated">
  <AppAt
    path={PATH}
    overrides={{
      [LIST]: groups(showroom(true)),
      [ACCOUNTS]: () =>
        json(200, {
          items: [
            {
              id: 'anna',
              username: 'anna',
              display_name: 'Anna Nováková',
              created_at: '2026-09-12T13:09:57.4639178Z',
              subject: 'user:anna',
              role: 'viewer',
              grants: ['viewer'],
            },
          ],
        }),
      [ROLES]: () =>
        json(200, {
          items: [
            {
              object: 'device_group:g-showroom',
              relation: 'operator',
              subject: 'user:anna',
            },
          ],
        }),
    }}
  />
</Story>

<Story name="Not An Administrator">
  <AppAt path={PATH} overrides={{ [LIST]: groups(showroom(false)) }} />
</Story>

<Story name="Loading">
  <AppAt path={PATH} overrides={{ [LIST]: pending }} />
</Story>

<Story name="Failed">
  <AppAt path={PATH} overrides={{ [LIST]: failed }} />
</Story>

<Story name="Refused">
  <AppAt path={PATH} overrides={{ [LIST]: refused }} />
</Story>

<Story name="Missing">
  <AppAt path={PATH} overrides={{ [LIST]: groups() }} />
</Story>
