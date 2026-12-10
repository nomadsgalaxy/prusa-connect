<!--
  This product's printer groups page: the library's screen, fed this server's
  groups, its printers and its people.
-->
<script lang="ts">
  import { translateFor } from '@prusa/connect-ui/i18n';
  import {
    SettingsPrinterGroupsScreen,
    SettingsScreen,
  } from '@prusa/connect-ui/shell';

  import { APP_NAMESPACE } from '../i18n';
  import type { AppContext } from '../screens';

  const t = translateFor(APP_NAMESPACE);

  let { ctx }: { ctx: AppContext } = $props();

  const groups = $derived(ctx.printerGroups);

  const printers = $derived(
    ctx.fleet.devices.map((device) => ({
      id: device.id,
      name: device.name,
    })),
  );

  const people = $derived(
    ctx.accounts.items.map((account) => ({
      subject: account.subject,
      name: account.display_name || account.username,
    })),
  );

  $effect(() => {
    void groups.load();
    void ctx.fleet.load();
    void ctx.accounts.load();
  });
</script>

<SettingsScreen title={t('app.nav.settings.printerGroups')}>
  <SettingsPrinterGroupsScreen {groups} {printers} {people} />
</SettingsScreen>
