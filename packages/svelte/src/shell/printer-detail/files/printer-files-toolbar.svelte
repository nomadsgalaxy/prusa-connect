<!-- What sits over the listing. -->
<script lang="ts">
  import FolderPlusIcon from '@lucide/svelte/icons/folder-plus';
  import InfoIcon from '@lucide/svelte/icons/info';
  import Trash2Icon from '@lucide/svelte/icons/trash-2';

  import type { Snippet } from 'svelte';

  import { t } from '../../../i18n';
  import {
    BulkBar,
    Button,
    ListingSearch,
    Popover,
    PopoverContent,
    PopoverTrigger,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    type Selection,
  } from '../../../primitives';
  import type { PrinterFileEntry } from './types';

  let {
    selection,
    deletable,
    deleteRefusal,
    query,
    drives,
    drive,
    canCreateFolder,
    nameOf,
    onQuery,
    onDelete,
    onOpenDrive,
    onNewFolder,
    controls,
  }: {
    selection: Selection<string>;
    /** Of the ticked rows, the ones the printer would let go. */
    deletable: readonly PrinterFileEntry[];
    /** Why none of the ticked rows can go. Undefined while one can. */
    deleteRefusal?: string | undefined;
    query: string;
    drives: readonly PrinterFileEntry[];
    drive: string;
    canCreateFolder: boolean;
    nameOf: (entry: PrinterFileEntry) => string;
    onQuery: (next: string) => void;
    onDelete: () => void;
    onOpenDrive: (path: string) => void;
    onNewFolder: () => void;
    controls?: Snippet | undefined;
  } = $props();

  const refusalId = $props.id();
</script>

<BulkBar
  count={selection.count}
  label={t('printerDetailFiles.bulk.selected', { count: selection.count })}
  selectAllLabel={selection.count < selection.total
    ? t('printerDetailFiles.bulk.selectAll', { count: selection.total })
    : undefined}
  onSelectAll={() => {
    selection.selectAll();
  }}
  clearLabel={t('printerDetailFiles.bulk.clear')}
  onClear={() => {
    selection.clear();
  }}
  {actions}
  {idle}
/>

{#snippet actions()}
  <!-- A refused Delete stays. Its reason sits behind an info button in the bar,
       which keeps its height, so the listing under it never moves. -->
  <Button
    variant="destructive"
    size="sm"
    class="shrink-0"
    disabled={deletable.length === 0}
    aria-describedby={deleteRefusal === undefined ? undefined : refusalId}
    onclick={() => {
      onDelete();
    }}
  >
    <Trash2Icon aria-hidden="true" />
    {t('printerDetailFiles.action.delete')}
  </Button>
  {#if deleteRefusal !== undefined}
    <span id={refusalId} class="sr-only">{deleteRefusal}</span>
    <Popover>
      <PopoverTrigger>
        {#snippet child({ props })}
          <!-- An icon alone, because a phone-width bar has no room for a word. -->
          <Button
            {...props}
            variant="ghost"
            size="icon-sm"
            class="shrink-0"
            label={t('printerDetailFiles.delete.why')}
          >
            <InfoIcon aria-hidden="true" />
          </Button>
        {/snippet}
      </PopoverTrigger>
      <PopoverContent class="text-sm">{deleteRefusal}</PopoverContent>
    </Popover>
  {/if}
{/snippet}

{#snippet idle()}
  <div class="flex w-full flex-wrap items-center gap-2">
    {#if drives.length > 1}
      {@render driveSelect()}
    {/if}
    <ListingSearch
      class="min-w-40 flex-1"
      value={query}
      onValue={(next: string) => {
        onQuery(next);
      }}
      label={t('printerDetailFiles.search.label')}
      placeholder={t('printerDetailFiles.search.placeholder')}
    />
    {#if canCreateFolder || controls}
      <div class="ms-auto flex flex-wrap items-center gap-2">
        {#if canCreateFolder}
          <Button
            variant="secondary"
            size="field"
            class="shrink-0"
            onclick={() => {
              onNewFolder();
            }}
          >
            <FolderPlusIcon aria-hidden="true" />
            {t('printerDetailFiles.action.newFolder')}
          </Button>
        {/if}
        {@render controls?.()}
      </div>
    {/if}
  </div>
{/snippet}

{#snippet driveSelect()}
  <!-- Named on the content as well as the trigger. -->
  <Select
    value={drive}
    onValueChange={(path: string) => onOpenDrive(path)}
    items={drives.map((entry) => ({
      value: entry.path,
      label: nameOf(entry),
    }))}
  >
    <SelectTrigger
      size="sm"
      aria-label={t('printerDetailFiles.drive.label')}
      class="w-fit shrink-0"
    >
      <SelectValue />
    </SelectTrigger>
    <SelectContent aria-label={t('printerDetailFiles.drive.label')}>
      {#each drives as entry (entry.path)}
        <SelectItem value={entry.path}>
          {nameOf(entry)}
        </SelectItem>
      {/each}
    </SelectContent>
  </Select>
{/snippet}
