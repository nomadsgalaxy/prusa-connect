<!-- Every printer group, in whichever of the two shapes fits. -->
<script lang="ts">
  import SortableTableHead from '../../primitives/table/sortable-table-head.svelte';
  import type { ListingState } from '../../primitives';

  import PencilIcon from '@lucide/svelte/icons/pencil';
  import StarIcon from '@lucide/svelte/icons/star';
  import StarOffIcon from '@lucide/svelte/icons/star-off';
  import Trash2Icon from '@lucide/svelte/icons/trash-2';

  import { formatNumber, t } from '../../i18n';
  import {
    ABOVE_ROW_LINK,
    Badge,
    DataRow,
    type DataRowValue,
    DropdownMenuItem,
    LINKED_ROW,
    ROW_LINK,
    RowActions,
    RowList,
    Table,
    TableBody,
    TableCaption,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
    SORT_DIRECTION,
  } from '../../primitives';
  import type { GroupFieldId, GroupRow } from './types';

  let {
    rows,
    listing,
    view,
    busy,
    shows,
    groupHref,
    onRename,
    onMakeDefault,
    onClearDefault,
    onDelete,
  }: {
    rows: readonly GroupRow[];
    listing: ListingState<GroupRow>;
    /** `table` or `rows`, as the toolbar's view switch holds it. */
    view: string;
    /** A write is in flight, so every control that starts another one waits. */
    busy: boolean;
    shows: (field: GroupFieldId) => boolean;
    groupHref: (id: string) => string;
    onRename: (row: GroupRow) => void;
    onMakeDefault: (row: GroupRow) => void;
    onClearDefault: (row: GroupRow) => void;
    onDelete: (row: GroupRow) => void;
  } = $props();

  // A count the reader may not read is no count, not a zero.
  const countOf = (value: number | undefined): string =>
    value === undefined ? '—' : formatNumber(value);

  const secondaries = (row: GroupRow): DataRowValue[] => [
    row.isDefault && t('printerGroups.default'),
    shows('printers') &&
      t('printerGroups.printers.count', { count: row.printers }),
    shows('people') &&
      row.people !== undefined &&
      t('printerGroups.people.count', { count: row.people }),
  ];
</script>

{#snippet sortHead(field: string, label: string)}
  {@const order =
    listing.sort?.field === field ? listing.sort.order : undefined}
  <SortableTableHead
    {label}
    direction={order && SORT_DIRECTION[order]}
    onSort={(order: 'asc' | 'desc' | undefined) => {
      if (order !== undefined) listing.setSort(field, order);
    }}
  />
{/snippet}

{#snippet menu(row: GroupRow)}
  <!-- Renaming, deleting and the default are the org admin's alone. -->
  {#if row.group.manage}
    <RowActions name={row.name} class={ABOVE_ROW_LINK}>
      <DropdownMenuItem
        disabled={busy}
        onSelect={() => {
          onRename(row);
        }}
      >
        <PencilIcon aria-hidden="true" />
        {t('printerGroups.rename')}
      </DropdownMenuItem>
      {#if row.isDefault}
        <DropdownMenuItem
          disabled={busy}
          onSelect={() => {
            onClearDefault(row);
          }}
        >
          <StarOffIcon aria-hidden="true" />
          {t('printerGroups.clearDefault')}
        </DropdownMenuItem>
      {:else}
        <DropdownMenuItem
          disabled={busy}
          onSelect={() => {
            onMakeDefault(row);
          }}
        >
          <StarIcon aria-hidden="true" />
          {t('printerGroups.makeDefault')}
        </DropdownMenuItem>
      {/if}
      <!-- Kept and disabled for the default: a printer needs somewhere to land. -->
      <DropdownMenuItem
        variant="destructive"
        disabled={busy || row.isDefault}
        onSelect={() => {
          onDelete(row);
        }}
      >
        <Trash2Icon aria-hidden="true" />
        {t('printerGroups.delete')}
      </DropdownMenuItem>
    </RowActions>
  {/if}
{/snippet}

{#snippet marks(row: GroupRow)}
  {#if row.isDefault}
    <Badge variant="outline">{t('printerGroups.default')}</Badge>
  {/if}
{/snippet}

{#snippet table()}
  <Table>
    <TableCaption class="sr-only">{t('printerGroups.caption')}</TableCaption>
    <TableHeader>
      <TableRow>
        {@render sortHead('name', t('printerGroups.name'))}
        {#if shows('printers')}{@render sortHead(
            'printers',
            t('printerGroups.printers'),
          )}{/if}
        {#if shows('people')}{@render sortHead(
            'people',
            t('printerGroups.people'),
          )}{/if}
        <TableHead class="sr-only">{t('printerGroups.actions')}</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>
      {#each rows as row (row.id)}
        <TableRow class={LINKED_ROW}>
          <TableCell>
            <span class="flex items-center gap-2 whitespace-nowrap">
              <a
                href={groupHref(row.id)}
                class={[
                  'font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background',
                  ROW_LINK,
                ]}>{row.name}</a
              >
              {@render marks(row)}
            </span>
          </TableCell>
          {#if shows('printers')}
            <TableCell class="tabular-nums">{countOf(row.printers)}</TableCell>
          {/if}
          {#if shows('people')}
            <TableCell class="tabular-nums">{countOf(row.people)}</TableCell>
          {/if}
          <TableCell class="text-right">{@render menu(row)}</TableCell>
        </TableRow>
      {/each}
    </TableBody>
  </Table>
{/snippet}

{#snippet stacked()}
  <RowList>
    {#each rows as row (row.id)}
      <DataRow
        primary={row.name}
        href={groupHref(row.id)}
        wrapValues
        secondaryValues={secondaries(row)}
      >
        {#snippet actions()}
          {@render menu(row)}
        {/snippet}
      </DataRow>
    {/each}
  </RowList>
{/snippet}

<div class="@container/groups">
  {#if view === 'table'}
    <div class="hidden @[36rem]/groups:block">{@render table()}</div>
    <div class="@[36rem]/groups:hidden">{@render stacked()}</div>
  {:else}
    {@render stacked()}
  {/if}
</div>
