<script lang="ts">
  import HardDriveDownloadIcon from '@lucide/svelte/icons/hard-drive-download';
  import PlayIcon from '@lucide/svelte/icons/play';
  import Trash2Icon from '@lucide/svelte/icons/trash-2';

  import { t } from '../../../i18n';
  import {
    ABOVE_ROW_LINK,
    DropdownMenuItem,
    RowActions,
  } from '../../../primitives';
  import type { PrinterFileEntry, PrinterFileRowContext } from './types';

  let {
    entry,
    row,
  }: {
    entry: PrinterFileEntry;
    row: PrinterFileRowContext;
  } = $props();

  const print = $derived(row.printControl(entry));
  // Delete is always offered, so every file and folder has its menu.
  const remove = $derived(row.deleteControl(entry));
  // A folder gets no module entries, so its menu stays the panel's own.
  const hosted = $derived(!entry.folder && row.fileActions !== undefined);
</script>

{#snippet items()}
  {#if print}
    <DropdownMenuItem
      disabled={print.disabled}
      onSelect={() => row.onPrint(entry)}
    >
      <PlayIcon aria-hidden="true" />
      <!-- The menu is the one place on this row with the width for the. -->
      <span class="flex max-w-64 flex-col">
        <span>{t('printerDetailFiles.action.print')}</span>
        {#if print.reason}
          <span class="text-xs text-muted-foreground">{print.reason}</span>
        {/if}
      </span>
    </DropdownMenuItem>
  {/if}
  {#if row.canFlash(entry)}
    <DropdownMenuItem
      onSelect={() => {
        row.onFlash(entry);
      }}
    >
      <HardDriveDownloadIcon aria-hidden="true" />
      {t('printerDetail.files.action.flash')}
    </DropdownMenuItem>
  {/if}
  <!-- A refused Delete stays reachable by the arrow keys, so its reason is
       read out: it is marked aria-disabled rather than disabled, and
       choosing it does nothing. bits-ui writes its own aria-disabled, so
       the mark goes on after its props. -->
  <DropdownMenuItem
    variant={remove.disabled ? 'default' : 'destructive'}
    class={remove.disabled
      ? 'text-disabled-foreground aria-disabled:focus:text-disabled-foreground'
      : undefined}
    onSelect={(event: Event) => {
      if (remove.disabled) {
        event.preventDefault();
        return;
      }
      row.onDelete(entry);
    }}
  >
    {#snippet child({ props })}
      <div {...props} aria-disabled={remove.disabled || undefined}>
        <Trash2Icon aria-hidden="true" />
        <!-- Written under it rather than on hover, so a touch screen shows it. -->
        <span class="flex max-w-64 flex-col">
          <span>{t('printerDetailFiles.action.delete')}</span>
          {#if remove.reason}
            <span class="text-xs text-muted-foreground">{remove.reason}</span>
          {/if}
        </span>
      </div>
    {/snippet}
  </DropdownMenuItem>
{/snippet}

{#if hosted}
  {@render row.fileActions?.(entry, items)}
{:else}
  <RowActions name={row.nameOf(entry)} class={ABOVE_ROW_LINK}>
    {@render items()}
  </RowActions>
{/if}
