<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import DownloadIcon from '@lucide/svelte/icons/download';
  import FolderInputIcon from '@lucide/svelte/icons/folder-input';
  import Trash2Icon from '@lucide/svelte/icons/trash-2';

  import Button from '../button/button.svelte';
  import Input from '../input/input.svelte';
  import BulkBar from './bulk-bar.svelte';

  const { Story } = defineMeta({
    title: 'Primitives/Bulk Bar',
    component: BulkBar,
  });
</script>

<!-- Nothing ticked: the row belongs to the whole listing. -->
<Story name="Default" asChild>
  <div class="w-full max-w-lg">
    <BulkBar
      count={0}
      label=""
      clearLabel="Clear selection"
      onClear={() => undefined}
    >
      {#snippet idle()}
        <Input class="flex-1" placeholder="Search this folder by name" />
      {/snippet}
    </BulkBar>
  </div>
</Story>

<!-- Ticked: the same row, the same height, a different subject. -->
<Story name="Selected" asChild>
  <div class="w-full max-w-lg">
    <BulkBar
      count={3}
      label="3 selected"
      clearLabel="Clear selection"
      onClear={() => undefined}
    >
      {#snippet actions()}
        <Button variant="destructive" size="sm" class="shrink-0">
          <Trash2Icon aria-hidden="true" />
          Delete
        </Button>
      {/snippet}
    </BulkBar>
  </div>
</Story>

<!-- Some rows ticked: the bar offers the rest of the folder, on every page. -->
<Story name="Offers Every Row" asChild>
  <div class="w-full max-w-lg">
    <BulkBar
      count={3}
      label="3 selected"
      selectAllLabel="Select all 40"
      onSelectAll={() => undefined}
      clearLabel="Clear selection"
      onClear={() => undefined}
    >
      {#snippet actions()}
        <Button variant="destructive" size="sm" class="shrink-0">
          <Trash2Icon aria-hidden="true" />
          Delete
        </Button>
      {/snippet}
    </BulkBar>
  </div>
</Story>

<!-- Too narrow for one row: the actions wrap, and Delete stays in view. -->
<Story name="Wraps In A Narrow Space" asChild>
  <div class="w-80">
    <BulkBar
      count={4}
      label="4 selected"
      selectAllLabel="Select all 40"
      onSelectAll={() => undefined}
      clearLabel="Clear selection"
      onClear={() => undefined}
    >
      {#snippet actions()}
        <Button variant="secondary" size="sm" class="shrink-0">
          <DownloadIcon aria-hidden="true" />
          Download 3 files
        </Button>
        <Button variant="secondary" size="sm" class="shrink-0">
          <FolderInputIcon aria-hidden="true" />
          Move to…
        </Button>
        <Button variant="destructive" size="sm" class="shrink-0">
          <Trash2Icon aria-hidden="true" />
          Delete
        </Button>
      {/snippet}
    </BulkBar>
  </div>
</Story>
