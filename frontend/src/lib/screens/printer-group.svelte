<!-- One printer group's page: its printers and who holds a role on it. -->
<script lang="ts">
  import { PrinterGroupScreen, printerHref } from '@prusa/connect-ui/shell';

  import { PATHS } from '../routes';
  import type { AppContext } from '../screens';

  let { ctx }: { ctx: AppContext } = $props();

  const id = $derived(ctx.params.id ?? '');
  const group = $derived(
    ctx.printerGroups.items.find((item) => item.id === id),
  );

  $effect(() => {
    void ctx.printerGroups.load();
    void ctx.fleet.load();
    void ctx.accounts.load();
  });
</script>

<PrinterGroupScreen
  {group}
  groups={ctx.printerGroups}
  printers={ctx.fleet.devices}
  people={ctx.accounts.items}
  self={ctx.session.principal?.id}
  groupsHref={PATHS.settingsPrinterGroups}
  printerHref={(device: string) => printerHref(device)}
/>
