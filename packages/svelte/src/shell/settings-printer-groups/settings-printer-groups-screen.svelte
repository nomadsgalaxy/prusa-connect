<!--
  Printer groups: a named set of printers a role is given on once. A printer
  put in a group later is covered by every role already written on it.
-->
<script lang="ts">
  import LayersIcon from '@lucide/svelte/icons/layers';
  import PlusIcon from '@lucide/svelte/icons/plus';
  import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';

  import type { PrinterGroup } from '../../data';
  import { describeFault, t } from '../../i18n';
  import {
    Button,
    Card,
    CardAction,
    CardContent,
    CardHeader,
    CardTitle,
    Checkbox,
    ConfirmDialog,
    EmptyState,
    FaultAlert,
    Label,
    ListingSkeleton,
    PromptDialog,
  } from '../../primitives';
  import PrinterGroupCard from './printer-group-card.svelte';
  import type { SettingsPrinterGroupsScreenProps } from './types';

  /**
   * The core refuses a name over 64 characters, so the field says so before
   * the send. UTF-16 units are never fewer than characters, so this refuses
   * nothing the core takes in Latin or Cyrillic and errs short elsewhere.
   */
  const MAXIMUM_NAME = 64;

  let { groups, printers, people }: SettingsPrinterGroupsScreenProps = $props();

  // The group a dialog is open for: a new one, one to rename, one to delete.
  let naming = $state<{ group?: PrinterGroup } | undefined>(undefined);
  let name = $state('');
  let deleting = $state<PrinterGroup | undefined>(undefined);
  let defaulting = $state<PrinterGroup | undefined>(undefined);
  // Off unless the admin asks: adopting gives the group's roles on printers.
  let adopt = $state(false);

  const isEmpty = $derived(groups.loaded && groups.items.length === 0);
  const waiting = $derived(groups.loading && !groups.loaded);

  // A read that never landed has no list to draw the refusal beside.
  const unread = $derived(
    !groups.loaded && groups.error !== undefined
      ? describeFault(groups.error)
      : undefined,
  );
  const refused = $derived(
    groups.loaded && groups.error !== undefined
      ? describeFault(groups.error)
      : undefined,
  );

  const nameError = $derived(
    name.trim().length > MAXIMUM_NAME
      ? t('printerGroups.name.tooLong', { max: MAXIMUM_NAME })
      : undefined,
  );

  const openNaming = (group?: PrinterGroup): void => {
    naming = group === undefined ? {} : { group };
    name = group?.name ?? '';
  };

  const closeNaming = (open: boolean): void => {
    if (open) return;
    naming = undefined;
    name = '';
  };

  const saveName = (): void => {
    const trimmed = name.trim();
    const group = naming?.group;
    closeNaming(false);
    if (trimmed === '' || trimmed.length > MAXIMUM_NAME) return;
    if (group === undefined) void groups.create(trimmed);
    else void groups.rename(group.id, trimmed);
  };
</script>

{#snippet addButton()}
  <Button
    size="md"
    disabled={groups.writing}
    onclick={() => {
      openNaming();
    }}
  >
    <PlusIcon aria-hidden="true" />
    {t('printerGroups.add')}
  </Button>
{/snippet}

<div class="flex flex-col gap-4">
  {#if refused !== undefined}
    <FaultAlert fault={refused} />
  {/if}

  <Card data-settings-panel>
    <CardHeader>
      <CardTitle>
        <h2 class="contents">{t('printerGroups.title')}</h2>
      </CardTitle>
      {#if !isEmpty && unread === undefined}
        <CardAction>
          {@render addButton()}
        </CardAction>
      {/if}
    </CardHeader>

    <CardContent class="flex flex-col gap-4">
      <p class="text-sm text-muted-foreground">{t('printerGroups.note')}</p>

      {#if waiting}
        <ListingSkeleton label={t('printerGroups.loading')} rows={3} />
      {:else if unread !== undefined}
        <EmptyState
          icon={TriangleAlertIcon}
          heading={unread.title}
          headingLevel="h3"
          description={unread.detail}
        />
      {:else if isEmpty}
        <EmptyState
          icon={LayersIcon}
          heading={t('printerGroups.empty.heading')}
          headingLevel="h3"
          description={t('printerGroups.empty.note')}
          action={addButton}
        />
      {/if}
    </CardContent>
  </Card>

  {#each groups.items as group (group.id)}
    <PrinterGroupCard
      {group}
      {groups}
      {printers}
      {people}
      onRename={() => {
        openNaming(group);
      }}
      onDelete={() => {
        deleting = group;
      }}
      onMakeDefault={() => {
        adopt = false;
        defaulting = group;
      }}
    />
  {/each}
</div>

{#if naming !== undefined}
  <PromptDialog
    open
    onOpenChange={closeNaming}
    title={naming.group === undefined
      ? t('printerGroups.add')
      : t('printerGroups.rename.title', { name: naming.group.name })}
    label={t('printerGroups.name')}
    value={name}
    onValueChange={(next: string) => {
      name = next;
    }}
    error={nameError}
    confirmLabel={t('printerGroups.name.save')}
    onConfirm={saveName}
  />
{/if}

{#if defaulting !== undefined}
  <ConfirmDialog
    open
    variant="confirm"
    onOpenChange={(open: boolean) => {
      if (!open) defaulting = undefined;
    }}
    title={t('printerGroups.makeDefault.title', { name: defaulting.name })}
    description={t('printerGroups.makeDefault.note')}
    confirmLabel={t('printerGroups.makeDefault')}
    onConfirm={() => {
      if (defaulting !== undefined)
        void groups.setDefault(defaulting.id, adopt);
      defaulting = undefined;
    }}
  >
    <div class="flex items-center gap-2">
      <Checkbox id="printer-groups-adopt" bind:checked={adopt} />
      <Label for="printer-groups-adopt" variant="option">
        {t('printerGroups.makeDefault.adopt')}
      </Label>
    </div>
  </ConfirmDialog>
{/if}

{#if deleting !== undefined}
  <ConfirmDialog
    open
    onOpenChange={(open: boolean) => {
      if (!open) deleting = undefined;
    }}
    title={t('printerGroups.delete.title', { name: deleting.name })}
    description={t('printerGroups.delete.note')}
    confirmLabel={t('printerGroups.delete')}
    onConfirm={() => {
      if (deleting !== undefined) void groups.remove(deleting.id);
      deleting = undefined;
    }}
  />
{/if}
