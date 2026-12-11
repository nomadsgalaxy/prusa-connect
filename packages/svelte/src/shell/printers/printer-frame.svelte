<!--
  One printer as a picture, for a wall a reader watches rather than reads.

  A printer with a camera draws it as the printer's Cameras tab does: its
  latest still frame, whole and never cropped, with the live view a reader
  can play over it.

  A printer with no camera draws its own artwork at the tile's ratio. That is
  the design's answer and not a placeholder: an empty grey box on a wall of
  them says a camera is loading, which is a different and wrong thing.
-->
<script lang="ts">
  import {
    PRINTER_STATE_LABEL_KEY,
    PRINTER_STATE_PROGRESS_TONE,
  } from '../../domain';
  import { t } from '../../i18n';
  import {
    ABOVE_ROW_LINK,
    AspectRatio,
    Badge,
    Card,
    CardTitle,
    ClippedName,
    PrinterIcon,
    Progress,
    ROW_LINK,
    Separator,
  } from '../../primitives';
  import CameraPicture from '../printer-cameras/camera-picture.svelte';
  import { cardToneOf, stateBadgeVariant } from './presentation';
  import type { PrinterFrameProps } from './types';

  let { row, camera, cameras, workspace, rowEnd }: PrinterFrameProps = $props();
  const feeds = $derived(cameras ?? (camera === undefined ? [] : [camera]));

  const titleId = $props.id();

  const progress = $derived(row.progress);

  const loud = $derived(row.tier === 'critical' || row.tier === 'attention');
</script>

<Card
  data-slot="printer-frame"
  role="region"
  aria-labelledby={titleId}
  tone={cardToneOf(row.tier)}
  density="flush"
  class="relative h-full overflow-hidden"
>
  <div
    data-slot="printer-frame-pictures"
    data-camera-group={feeds.length > 1 ? '' : undefined}
    class={[
      ABOVE_ROW_LINK,
      'pointer-events-none grid grid-cols-frames gap-6',
      feeds.length > 1 && 'gap-3 p-3',
    ]}
  >
    {#if feeds.length === 0}
      <AspectRatio ratio={16 / 9} class="bg-transparent">
        <div class="flex size-full items-center justify-center">
          <PrinterIcon
            model={row.artwork}
            reported={row.model}
            class="size-24"
          />
        </div>
      </AspectRatio>
    {:else}
      {#each feeds as feed (feed.camera.name)}
        <div class="relative min-w-0" data-camera-name={feed.camera.name}>
          {#if workspace}
            {@render workspace(feed)}
          {:else}
            <CameraPicture
              {...feed}
              alt={feeds.length > 1
                ? `${t('printers.camera.alt', { name: row.name })} · ${feed.camera.name}`
                : t('printers.camera.alt', { name: row.name })}
            />
          {/if}
        </div>
      {/each}
    {/if}
  </div>

  <div class="flex h-1 items-center">
    {#if progress === null}
      <Separator />
    {:else}
      <!-- The percentage is already written in the printer footer, so the bar is a
           second telling of it and is hidden from a screen reader. -->
      <Progress
        aria-hidden="true"
        value={progress}
        tone={PRINTER_STATE_PROGRESS_TONE[row.state]}
        size="sm"
        class="rounded-none"
      />
    {/if}
  </div>

  <div class="flex flex-col gap-1 p-3">
    <div class="flex items-baseline justify-between gap-2">
      <CardTitle id={titleId} class="min-w-0 text-sm font-bold">
        <h2 class="contents">
          <a
            href={row.detailHref}
            title={row.name}
            class={[
              ROW_LINK,
              'block truncate focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-ring focus-visible:after:ring-inset',
            ]}
          >
            {row.name}
          </a>
        </h2>
      </CardTitle>
      <span class="flex shrink-0 items-center gap-1">
        <!-- A module's control for this printer (ADR-20261112-62y), lifted
             above the frame's link. Empty, it takes no room. -->
        {#if rowEnd}
          <span class={[ABOVE_ROW_LINK, 'flex items-center empty:hidden']}
            >{@render rowEnd(row.id)}</span
          >
        {/if}
        <Badge variant={stateBadgeVariant(row.state)} class="shrink-0">
          {t(PRINTER_STATE_LABEL_KEY[row.state])}
        </Badge>
      </span>
    </div>

    <div
      data-slot="printer-frame-job"
      class="flex min-w-0 items-baseline justify-between gap-3 text-xs"
    >
      {#if row.jobName === undefined}
        <p class="min-w-0 text-muted-foreground">{t('printers.noJob')}</p>
      {:else}
        <ClippedName name={row.jobName} class="min-w-0 text-xs" />
      {/if}
      {#if progress !== null}
        <span
          data-slot="printer-frame-progress"
          class="shrink-0 font-mono tabular-nums">{progress}%</span
        >
      {/if}
    </div>

    {#if loud && row.statusNote !== undefined}
      <p
        class={[
          'text-xs',
          row.tier === 'critical'
            ? 'text-destructive-text'
            : 'text-warning-text',
        ]}
      >
        {row.statusNote}
      </p>
    {/if}
  </div>
</Card>

<style>
  /* The pictures sit above the name's link, which stretches over the frame,
     and let a click through to it. Only what a person works lands on them. */
  [data-slot='printer-frame-pictures']
    :global(
      :is(
        a,
        button,
        input,
        select,
        textarea,
        [role='slider'],
        [role='switch'],
        [role='combobox'],
        [data-camera-settings]
      )
    ) {
    pointer-events: auto;
  }
</style>
