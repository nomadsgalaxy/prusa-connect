<!--
  This product's printer groups page: the library's listing, fed this
  server's groups and its people.
-->
<script lang="ts">
  import { translateFor } from '@prusa/connect-ui/i18n';
  import {
    SettingsPrinterGroupsScreen,
    SettingsScreen,
  } from '@prusa/connect-ui/shell';

  import { APP_NAMESPACE } from '../i18n';
  import { printerGroupHref } from '../routes';
  import type { AppContext } from '../screens';

  const t = translateFor(APP_NAMESPACE);

  let { ctx }: { ctx: AppContext } = $props();

  $effect(() => {
    void ctx.printerGroups.load();
    void ctx.signInRules.load();
    void ctx.accounts.load();
  });
</script>

<SettingsScreen title={t('app.nav.settings.printerGroups')}>
  <SettingsPrinterGroupsScreen
    groups={ctx.printerGroups}
    people={ctx.accounts.items}
    groupHref={printerGroupHref}
    rules={ctx.signInRules}
  />
</SettingsScreen>
