<!--
  The row over a listing that lets a reader tick rows.

  It swaps rather than appends: what a reader does to a selection and what they
  do to the whole listing are different jobs, and showing both at once doubles
  the row's width on a narrow pane. With a mouse pointer on a window wide enough
  for the controls the height is the same either way while everything fits on
  one row, so the listing under it does not jump as the first row is ticked.
  Touch-size buttons, which a touch screen and a narrow window both give, make
  the ticked bar a few pixels taller than the idle row, for its border and
  padding. A pane too narrow for one row gets more rows: a row that scrolls
  sideways leaves its last controls, on a phone Delete among them, past the
  edge with nothing to say they are there.
-->
<script lang="ts">
  import { Button } from '../button';
  import { Separator } from '../separator';
  import type { BulkBarProps } from './types';

  let {
    count,
    label,
    selectAllLabel,
    onSelectAll,
    clearLabel,
    onClear,
    actions,
    idle,
  }: BulkBarProps = $props();

  const offersAll = $derived(
    selectAllLabel !== undefined && onSelectAll !== undefined,
  );
</script>

<div
  class={[
    'flex h-auto min-h-input-height items-center gap-3',
    count > 0 &&
      'flex-wrap gap-y-1 rounded-md border border-border bg-accent px-3 py-1',
  ]}
>
  {#if count > 0}
    <p class="shrink-0 text-xs font-medium">{label}</p>
    <!-- Pinned: the separator's own full height would take the whole bar's
         height where a neighbour stretches it, and push the second row out. -->
    <Separator orientation="vertical" class="max-h-4 min-h-4 shrink-0" />
    {@render actions?.()}
    {#if offersAll}
      <Button
        variant="ghost"
        size="sm"
        class="ms-auto shrink-0"
        onclick={() => {
          onSelectAll?.();
        }}
      >
        {selectAllLabel}
      </Button>
    {/if}
    <Button
      variant="ghost"
      size="sm"
      class={['shrink-0', !offersAll && 'ms-auto']}
      onclick={() => {
        onClear();
      }}
    >
      {clearLabel}
    </Button>
  {:else}
    {@render idle?.()}
  {/if}
</div>
