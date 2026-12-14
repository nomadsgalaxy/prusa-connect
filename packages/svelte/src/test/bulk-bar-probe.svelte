<!--
  The selection bar with the actions a storage list gives it: three buttons
  with an icon each, then the bar's own "select all" and "clear". A test cannot
  write markup of its own, and the width the actions need is what it asserts on.

  Every word comes in as a prop, so the test says what it asserts on.
-->
<script lang="ts">
  import DownloadIcon from '@lucide/svelte/icons/download';
  import FolderInputIcon from '@lucide/svelte/icons/folder-input';
  import Trash2Icon from '@lucide/svelte/icons/trash-2';

  import BulkBar from '../primitives/bulk-bar/bulk-bar.svelte';
  import Button from '../primitives/button/button.svelte';

  interface Props {
    /** How wide the space the bar sits in is, in pixels. */
    width: number;
    /**
     * Seats the bar in a column that a taller neighbour stretches, as on the
     * Storage page. There the bar's height is known to its children, which
     * a bar on its own in a block does not give them.
     */
    stretched?: boolean;
    label: string;
    selectAllLabel: string;
    clearLabel: string;
    download: string;
    move: string;
    remove: string;
  }

  let {
    width,
    stretched = false,
    label,
    selectAllLabel,
    clearLabel,
    download,
    move,
    remove,
  }: Props = $props();
</script>

{#snippet actions()}
  <Button variant="secondary" size="sm" class="shrink-0">
    <DownloadIcon aria-hidden="true" />
    {download}
  </Button>
  <Button variant="secondary" size="sm" class="shrink-0">
    <FolderInputIcon aria-hidden="true" />
    {move}
  </Button>
  <Button variant="destructive" size="sm" class="shrink-0">
    <Trash2Icon aria-hidden="true" />
    {remove}
  </Button>
{/snippet}

<div
  data-part="space"
  class={['w-(--space)', stretched && 'flex items-stretch']}
  style:--space="{width}px"
>
  {#if stretched}
    <div class="flex min-w-0 flex-1 flex-col">
      {@render bar()}
    </div>
    <div class="h-60 w-px shrink-0"></div>
  {:else}
    {@render bar()}
  {/if}
</div>

{#snippet bar()}
  <BulkBar
    count={4}
    {label}
    {selectAllLabel}
    onSelectAll={() => undefined}
    {clearLabel}
    onClear={() => undefined}
    {actions}
  />
{/snippet}
