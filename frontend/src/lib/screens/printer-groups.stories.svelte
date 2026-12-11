<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import { emptyList, failed, pending, refused } from '../../../test/story/api';
  import AppAt from '../../../test/story/app-at.svelte';
  import { json } from '../../test/stub';

  const { Story } = defineMeta({ title: 'Screens/Settings/Printer Groups' });

  const LIST = 'GET /api/v1/device-groups';
</script>

<!--
  States the screen branches on: some groups, none, loading, failed and
  refused. Naming and deleting a group open dialogs and are skipped.
-->

<Story name="Groups">
  <AppAt
    path="/settings/printer-groups"
    overrides={{
      [LIST]: () =>
        json(200, {
          items: [
            {
              id: 'g-showroom',
              name: 'Showroom',
              devices: [],
              administer: true,
              default: false,
              manage: true,
              new_person_role: 'none',
            },
            {
              id: 'g-annex',
              name: 'Annex',
              devices: [],
              administer: true,
              default: true,
              manage: true,
              new_person_role: 'none',
            },
          ],
        }),
    }}
  />
</Story>

<Story name="Empty">
  <AppAt path="/settings/printer-groups" overrides={{ [LIST]: emptyList }} />
</Story>

<Story name="Loading">
  <AppAt path="/settings/printer-groups" overrides={{ [LIST]: pending }} />
</Story>

<Story name="Failed">
  <AppAt path="/settings/printer-groups" overrides={{ [LIST]: failed }} />
</Story>

<Story name="Refused">
  <AppAt path="/settings/printer-groups" overrides={{ [LIST]: refused }} />
</Story>
