<!--
  Printer groups: a named set of printers a role is given on once. A printer
  put in a group later is covered by every role already written on it. The
  listing leads to one group's page, where its printers and people are.
-->
<script lang="ts">
  import { compareValues } from '../../primitives/table/ordering';

  import LayersIcon from '@lucide/svelte/icons/layers';
  import PlusIcon from '@lucide/svelte/icons/plus';
  import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';

  import { describeFault, t } from '../../i18n';
  import {
    Button,
    Card,
    CardAction,
    CardContent,
    CardDescription,
    CardHeader,
    CardTitle,
    Checkbox,
    ConfirmDialog,
    EmptyState,
    FaultAlert,
    Label,
    type ListField,
    ListingNoMatch,
    ListingSearch,
    ListingSkeleton,
    ListingState,
    ListingToolbar,
    Pager,
    PromptDialog,
    viewModes,
  } from '../../primitives';
  import { browserStore, matches } from '../settings-people/presentation';
  import PrinterGroupsListing from './printer-groups-listing.svelte';
  import SignInRulesCard from './sign-in-rules-card.svelte';
  import { groupRowsOf, losingCount } from './presentation';
  import type {
    GroupFieldId,
    GroupRow,
    SettingsPrinterGroupsScreenProps,
  } from './types';

  /**
   * The core refuses a name over 64 characters, so the field says so before
   * the send. UTF-16 units are never fewer than characters, so this refuses
   * nothing the core takes in Latin or Cyrillic and errs short elsewhere.
   */
  const MAXIMUM_NAME = 64;

  let {
    groups,
    people,
    groupHref,
    rules,
    store = browserStore(),
  }: SettingsPrinterGroupsScreenProps = $props();

  const FIELDS: ListField[] = [
    { id: 'name', label: t('printerGroups.name'), required: true },
    { id: 'printers', label: t('printerGroups.printers') },
    { id: 'people', label: t('printerGroups.people') },
    { id: 'actions', label: t('printerGroups.actions'), required: true },
  ];

  // The group a dialog is open for: a new one, one to rename, one to delete.
  let naming = $state<{ row?: GroupRow } | undefined>(undefined);
  let name = $state('');
  let deleting = $state<GroupRow | undefined>(undefined);
  let defaulting = $state<GroupRow | undefined>(undefined);
  // Off unless the admin asks: adopting gives the group's roles on printers.
  let adopt = $state(false);

  let search = $state('');
  let toolbarRegion = $state<HTMLDivElement>();

  const everyone = $derived(groupRowsOf(groups));
  const rows = $derived(everyone.filter((row) => matches(search, row.name)));

  const sortValues = {
    name: (row: GroupRow) => row.name,
    printers: (row: GroupRow) => row.printers,
    people: (row: GroupRow) => row.people ?? -1,
  };

  const listing: ListingState<GroupRow> = new ListingState<GroupRow>({
    id: 'settings-printer-groups',
    fields: FIELDS,
    views: viewModes(['table', 'rows']),
    initialView: 'table',
    store: {
      read: (key) => store.read(key),
      write: (key, value) => store.write(key, value),
    },
    rows: () => rows,
    compare: (a, b) => {
      const sort = listing.sort;
      if (!sort || !Object.hasOwn(sortValues, sort.field)) return 0;
      const value = sortValues[sort.field as keyof typeof sortValues];
      return compareValues(value(a), value(b), sort.order);
    },
  });

  const shows = (field: GroupFieldId): boolean =>
    listing.fields.visible.includes(field);

  // Only the org admin makes a group, and the server says who that is on
  // every group it lists. With none listed yet, the button is offered and a
  // refusal is drawn by its code.
  const mayCreate = $derived(
    groups.items.length === 0 || groups.items.some((group) => group.manage),
  );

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

  const losing = $derived(
    deleting === undefined ? 0 : losingCount(groups.roles(deleting.id), people),
  );

  const openNaming = (row?: GroupRow): void => {
    naming = row === undefined ? {} : { row };
    name = row?.name ?? '';
  };

  const closeNaming = (open: boolean): void => {
    if (open) return;
    naming = undefined;
    name = '';
  };

  const saveName = (): void => {
    const trimmed = name.trim();
    const row = naming?.row;
    closeNaming(false);
    if (trimmed === '' || trimmed.length > MAXIMUM_NAME) return;
    if (row === undefined) void groups.create(trimmed);
    else void groups.rename(row.id, trimmed);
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
      {#if !isEmpty && unread === undefined && mayCreate}
        <CardAction>
          {@render addButton()}
        </CardAction>
      {/if}
    </CardHeader>

    <CardContent class="flex flex-col gap-4">
      <CardDescription>{t('printerGroups.note')}</CardDescription>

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
      {:else}
        <div bind:this={toolbarRegion}>
          <ListingToolbar
            fields={FIELDS}
            fieldState={listing.fields}
            view={listing.view}
            search={searchBox}
          />
        </div>

        {#if rows.length === 0}
          <ListingNoMatch
            heading={t('printerGroups.noMatch.heading', {
              search: search.trim(),
            })}
            headingLevel="h3"
            clearLabel={t('primitives.listing.clearSearch')}
            onClear={() => {
              search = '';
              listing.setPage(0);
              toolbarRegion?.querySelector('input')?.focus();
            }}
          />
        {:else}
          <PrinterGroupsListing
            {listing}
            rows={listing.page}
            view={listing.view.value}
            busy={groups.writing}
            {shows}
            {groupHref}
            onRename={(row: GroupRow) => {
              openNaming(row);
            }}
            onMakeDefault={(row: GroupRow) => {
              adopt = false;
              defaulting = row;
            }}
            onClearDefault={(row: GroupRow) => {
              void groups.clearDefault(row.id);
            }}
            onDelete={(row: GroupRow) => {
              deleting = row;
            }}
          />

          {#if listing.pager}
            <Pager {...listing.pager} total={listing.total} />
          {/if}
        {/if}
      {/if}
    </CardContent>
  </Card>

  {#if rules?.loaded}
    <SignInRulesCard {rules} groups={groups.items} {people} />
  {/if}
</div>

{#snippet searchBox()}
  <ListingSearch
    value={search}
    onValue={(next: string) => {
      search = next;
    }}
    label={t('printerGroups.search')}
    placeholder={t('printerGroups.search')}
  />
{/snippet}

{#if naming !== undefined}
  <PromptDialog
    open
    onOpenChange={closeNaming}
    title={naming.row === undefined
      ? t('printerGroups.add')
      : t('printerGroups.rename.title', { name: naming.row.name })}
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
  >
    {#if losing > 0}
      <p class="text-sm font-medium">
        {t('printerGroups.delete.losing', { count: losing })}
      </p>
    {/if}
  </ConfirmDialog>
{/if}
