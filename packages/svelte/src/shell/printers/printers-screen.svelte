<!-- This screen lists the printers, however many this server holds. -->
<script lang="ts">
  import ArchiveIcon from '@lucide/svelte/icons/archive';
  import InboxIcon from '@lucide/svelte/icons/inbox';
  import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';
  import PlusIcon from '@lucide/svelte/icons/plus';
  import { untrack } from 'svelte';

  import {
    PRINTER_STATE_LABEL_KEY,
    printerStateOf,
    tagKey,
  } from '../../domain';
  import { t } from '../../i18n';
  import {
    Button,
    Card,
    CardContent,
    CardHeader,
    clearFacets,
    EmptyState,
    type FacetDimension,
    type ListField,
    ListingNoMatch,
    ListingSearch,
    ListingSort,
    ListingState,
    ListingToolbar,
    PageHeader,
    Pager,
    Skeleton,
    sourcePathText,
    Toggle,
    viewModes,
  } from '../../primitives';
  import { LOCAL_SOURCE } from '../../data';
  import FleetIssueSummary from './fleet-issue-summary.svelte';
  import { browserStore, inHeldOrder, printerRowOf } from './presentation';
  import PrinterCard from './printer-card.svelte';
  import { packCameraRows } from './camera-order';
  import PrinterFrame from './printer-frame.svelte';
  import PrintersListing from './printers-listing.svelte';
  import type {
    FleetListingSource,
    PrinterFieldId,
    PrinterRow,
    PrintersScreenProps,
  } from './types';

  let {
    listing,
    thumbnailFor,
    printerCount,
    tags,
    servers,
    cameras,
    retired: retiredPort,
    onAdd,
    actions,
    store = browserStore(),
    cardLine,
    rowEnd,
    issues,
    nearby,
  }: PrintersScreenProps = $props();

  type SortField = FleetListingSource['sorts'][number]['field'];
  let frameSort = $state<{ field: string; order: 'asc' | 'desc' }>({
    field: 'camera',
    order: 'asc',
  });

  const GRID = 'grid auto-rows-fr gap-6 grid-cols-printers';

  const SEARCH_DEBOUNCE_MS = 250;

  /** The query parameter of the server filter. */
  const SOURCE = 'source';

  const FIELDS: ListField[] = [
    { id: 'printer', label: t('printers.printer'), required: true },
    { id: 'state', label: t('printers.state') },
    { id: 'job', label: t('printers.job') },
    { id: 'progress', label: t('printers.progress') },
    { id: 'nozzle', label: t('printers.nozzle') },
    { id: 'bed', label: t('printers.bed') },
    { id: 'chamber', label: t('printers.chamber') },
    { id: 'material', label: t('printers.material') },
    { id: 'issue', label: t('printers.issue') },
    { id: 'actions', label: t('printers.actions'), required: true },
  ];

  const SORT_LABEL_KEY: Record<SortField, string> = {
    camera: 'printers.sort.cameraFirst',
    urgency: 'printers.sort.urgency',
    name: 'printers.sort.name',
    model: 'printers.sort.model',
    state: 'printers.sort.state',
    last_seen: 'printers.sort.last_seen',
    id: 'printers.sort.id',
    source: 'printers.sort.source',
  };

  // The strip owns severity, so it has no facet here.
  const FACET_LABEL_KEY: Partial<
    Record<FleetListingSource['filters'][number]['param'], string>
  > = {
    state: 'printers.state',
    model: 'printers.type',
    tag: 'printers.tags',
    source: 'printers.filter.server',
    group: 'printers.groups',
  };

  const listingState = new ListingState<PrinterRow>({
    id: 'printers',
    fields: FIELDS,
    views: viewModes(['table', 'cards', 'frames']),
    initialView: 'cards',
    store: {
      read: (key) => store.read(key),
      write: (key, value) => store.write(key, value),
    },
    rows: () =>
      listing.items.map((device) => {
        const row = printerRowOf(
          device,
          issues && ((reason: string) => issues.entryOf(reason)),
        );
        const path = device.job?.path;
        if (
          row.jobName !== undefined &&
          path &&
          device.actions?.includes('operate') !== false
        ) {
          row.jobThumbnailUrl = thumbnailFor?.(device.id, path);
        }
        return row;
      }),
    total: () => listing.total,
  });

  // Keyed by the filter's query parameter. The tags are the host's, so they
  // are not held here, and neither are the servers of a host that keeps them.
  let own = $state.raw<Record<string, string[]>>({});
  const selection = $derived<Record<string, readonly string[]>>(
    servers === undefined ? own : { ...own, [SOURCE]: servers.chosen },
  );

  // The card order as it stood when a card's menu opened. The server re-sorts
  // as printers change state, and a card moving under the pointer would hand
  // its open menu's click to another printer. The rows stay live; only their
  // order waits until the menu shuts. A card that leaves the page takes its
  // menu with it and never reports it shut, so its absence lets go too.
  let held = $state.raw<{ id: string; order: readonly string[] }>();
  const cardRows = $derived(
    held !== undefined && listingState.page.some((row) => row.id === held?.id)
      ? inHeldOrder(listingState.page, held.order)
      : listingState.page,
  );
  let ownRetired = $state(false);
  const retired = $derived(retiredPort?.shown ?? ownRetired);
  let typed = $state('');
  let search = $state('');
  let typing: ReturnType<typeof setTimeout> | undefined;

  const chosenTags = $derived(tags?.chosen ?? []);
  const chosenKeys = $derived(new Set(chosenTags.map(tagKey)));

  const filters = $derived<Record<string, readonly string[]>>(
    tags === undefined ? selection : { ...selection, tag: chosenTags },
  );

  // Before the first answer nothing is advertised and the listing checks the
  // field itself; after it, a remembered field the server dropped is not sent.
  const sort = $derived.by(() => {
    const held =
      listingState.view.value === 'frames' && cameras !== undefined
        ? frameSort
        : listingState.sort;
    if (held === undefined) return undefined;
    const offered =
      listing.sorts.length === 0 ||
      listing.sorts.some((one) => one.field === held.field);

    return offered ? held : undefined;
  });
  const sortField = $derived(sort?.field);
  const sortOrder = $derived(sort?.order);
  const pageSize = $derived(listingState.pager?.pageSize ?? 0);

  $effect(() => {
    const query = {
      page: listingState.pageIndex,
      pageSize,
      filters,
      search,
      sort: sortField,
      order: sortOrder,
      retired: retired ? ('only' as const) : ('exclude' as const),
    };
    // `setQuery` reads the listing's own state; this effect follows only the query.
    untrack(() => {
      listing.setQuery(query);
    });
  });

  // The listing steps back a page when printers left past the one on screen.
  $effect(() => {
    const at = listing.query.page;
    untrack(() => {
      if (at !== listingState.pageIndex) listingState.setPage(at);
    });
  });

  $effect(() => () => {
    clearTimeout(typing);
  });

  const choose = (param: string, next: string[]): void => {
    if (param === 'tag') {
      tags?.onChange(next);
    } else if (param === SOURCE && servers !== undefined) {
      servers.onChange(next);
    } else {
      own = { ...own, [param]: next };
    }
    listingState.setPage(0);
  };

  const typeSearch = (next: string): void => {
    typed = next;
    clearTimeout(typing);
    typing = setTimeout(() => {
      search = next;
      listingState.setPage(0);
    }, SEARCH_DEBOUNCE_MS);
  };

  const filtersActive = $derived(
    chosenTags.length > 0 ||
      (servers?.chosen.length ?? 0) > 0 ||
      (selection.severity?.length ?? 0) > 0 ||
      listingState.facets.some((facet) => facet.selected.length > 0),
  );

  // The host holds the chosen tags and may hold the servers, so they are let go
  // once here and never through a facet. The held selection also covers the
  // severity strip.
  const clearFilters = (): void => {
    own = {};
    clearFacets(
      listingState.facets.filter(({ id }) => id !== 'tag' && id !== SOURCE),
    );
    if (chosenTags.length > 0) choose('tag', []);
    if ((servers?.chosen.length ?? 0) > 0) choose(SOURCE, []);
  };

  const clearSearchAndFilters = (): void => {
    typeSearch('');
    clearFilters();
  };

  const sortBy = (field: string, order: 'asc' | 'desc'): void => {
    if (listingState.view.value === 'frames' && cameras !== undefined)
      frameSort = { field, order };
    else listingState.setSort(field, order);
    listingState.setPage(0);
  };

  const labelFor = (param: string): ((value: string) => string) => {
    if (param === SOURCE) {
      return (value) =>
        value === LOCAL_SOURCE
          ? t('printers.source.local')
          : sourcePathText(value.split('/'));
    }
    if (param === 'state') {
      return (value) => t(PRINTER_STATE_LABEL_KEY[printerStateOf(value)]);
    }

    // A group is filtered by its id and read by the name the server sends.
    if (param === 'group') {
      const names = new Map(
        (
          listing.filters.find((one) => one.param === 'group')?.values ?? []
        ).map((entry) => [entry.value, entry.label ?? entry.value]),
      );

      return (value) => names.get(value) ?? value;
    }

    return (value) => value;
  };

  // A tag spelled another way in the address is the tag the server lists.
  const selectedOf = (param: string, values: readonly string[]): string[] =>
    param === 'tag'
      ? values.filter((value) => chosenKeys.has(tagKey(value)))
      : [...(selection[param] ?? [])];

  const searchFilter = $derived(
    listing.filters.find((one) => one.param === 'search'),
  );

  // A fleet with no printer of a server below has no use for the server
  // filter or the order by server. A link that chose a server still shows the
  // filter, so it can be taken off.
  const chosenServers = $derived(selection[SOURCE] ?? []);
  const sourced = $derived(
    chosenServers.some((value) => value !== LOCAL_SOURCE) ||
      listing.filters.some(
        (one) =>
          one.param === SOURCE &&
          (one.values ?? []).some((entry) => entry.value !== LOCAL_SOURCE),
      ),
  );

  // The tag filter needs a host that keeps the chosen tags.
  $effect(() => {
    listingState.setFacets([
      ...listing.filters.flatMap((one): FacetDimension[] => {
        const label = FACET_LABEL_KEY[one.param];
        if (one.kind !== 'multi' || label === undefined) return [];
        if (one.param === 'tag' && tags === undefined) return [];
        if (one.param === SOURCE && !sourced) return [];
        const listed = (one.values ?? []).map((entry) => entry.value);
        const values =
          one.param === SOURCE
            ? [...new Set([...listed, ...chosenServers])]
            : listed;

        return [
          {
            id: one.param,
            label: t(label),
            values,
            counts: new Map(
              (one.values ?? []).map((entry) => [entry.value, entry.count]),
            ),
            selected: selectedOf(one.param, values),
            onSelectedChange: (next: string[]) => {
              choose(one.param, next);
            },
            labelFor: labelFor(one.param),
          },
        ];
      }),
    ]);
  });

  // The field and direction the server ordered this page by, until the reader
  // picks one.
  const shownField = $derived(sort?.field ?? listing.sort);
  const shownOrder = $derived(sort?.order ?? listing.order ?? 'asc');
  let frameColumns = $state(1);
  // CSS dense placement changes visual order only; DOM order must match keyboard order.
  const measureFrameColumns = (node: HTMLElement): (() => void) => {
    const measure = (): void => {
      frameColumns = Math.max(
        1,
        getComputedStyle(node).gridTemplateColumns.split(/\s+/).length,
      );
    };
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    measure();
    return () => observer.disconnect();
  };
  const frameRows = $derived(
    shownField === 'camera' && shownOrder === 'asc'
      ? packCameraRows(
          listingState.page,
          frameColumns,
          (row) =>
            cameras?.feedsFor?.(row.id).length ??
            (cameras?.feedFor(row.id) ? 1 : 0),
        )
      : listingState.page,
  );

  const sorts = $derived(
    sourced
      ? listing.sorts
      : listing.sorts.filter(({ field }) => field !== SOURCE),
  );

  const sortChoices = $derived(
    sorts
      .filter(
        ({ field }) =>
          field !== 'camera' || listingState.view.value === 'frames',
      )
      .map(({ field, default_order }) => ({
        field,
        label: t(SORT_LABEL_KEY[field]),
        order: default_order,
        ...(field === 'camera' && {
          directionLabels: {
            asc: t('printers.sort.cameraFirst'),
            desc: t('printers.sort.cameraLast'),
          },
        }),
      })),
  );

  const shows = (field: PrinterFieldId): boolean =>
    listingState.fields.visible.includes(field);

  const fleetIsEmpty = $derived(
    printerCount === 0 && listing.total === 0 && !retired,
  );
</script>

{#snippet addButton(compact = false)}
  <Button
    size={compact ? 'md' : 'lg'}
    onclick={() => {
      onAdd();
    }}
  >
    <PlusIcon aria-hidden="true" />
    {t('printers.add')}
  </Button>
{/snippet}

{#snippet retiredToggle()}
  <Toggle
    pressed={retired}
    onPressedChange={(next: boolean) => {
      if (retiredPort === undefined) ownRetired = next;
      else retiredPort.onChange(next);
      listingState.setPage(0);
    }}
  >
    <ArchiveIcon aria-hidden="true" />
    {t('printers.retired.only')}
  </Toggle>
{/snippet}

{#snippet headerActions()}
  {@render retiredToggle()}
  <!-- Hidden rather than left out, so the toggle stays under the pointer
       that pressed it, and a second press cannot land on add instead. -->
  <div class={retired ? 'invisible' : undefined}>
    {@render addButton(true)}
  </div>
{/snippet}

{#snippet cards(layout: string)}
  <div class={layout}>
    {#each cardRows as row (row.id)}
      <PrinterCard
        {row}
        {shows}
        onMenuOpenChange={(open: boolean) => {
          held = open
            ? { id: row.id, order: cardRows.map((one) => one.id) }
            : undefined;
        }}
        {...actions === undefined ? {} : { actions }}
        {...cardLine === undefined ? {} : { line: cardLine }}
        {rowEnd}
      />
    {/each}
  </div>
{/snippet}

{#snippet issueStrip()}
  <FleetIssueSummary
    counts={listing.issues?.by_severity}
    selected={selection.severity ?? []}
    onSelectedChange={(next: string[]) => {
      choose('severity', next);
    }}
  />
{/snippet}

{#snippet searchBox()}
  <ListingSearch
    value={typed}
    onValue={typeSearch}
    label={t('printers.search')}
    placeholder={t('printers.search')}
    maxlength={searchFilter?.max_length}
  />
{/snippet}

{#snippet beforeControls()}
  {@render issueStrip()}

  {#if sortChoices.length > 0 && listingState.view.value !== 'table'}
    <ListingSort
      choices={sortChoices}
      field={shownField}
      order={shownOrder}
      onSort={sortBy}
    />
  {/if}
{/snippet}

<div class="flex flex-col gap-6">
  <!-- An empty fleet offers the add act in its empty state, but the retired
       printers stay reachable. The retired list offers no add, because a
       printer added there would land in the other list, and its heading says
       which list is on screen: the cards of both look alike. -->
  <PageHeader
    title={retired ? t('printers.retired.only') : t('printers.title')}
    actions={fleetIsEmpty ? retiredToggle : headerActions}
  />

  <Card density="flush" radius="md">
    <div
      class="flex min-w-0 flex-col gap-section-inline p-panel-padding-mobile @lg/card:p-panel-padding @lg/card:pt-section-block"
    >
      {#if listing.loaded && listing.error === undefined && !fleetIsEmpty}
        <ListingToolbar
          search={searchFilter === undefined ? undefined : searchBox}
          {beforeControls}
          facets={listingState.facets}
          fields={FIELDS}
          fieldState={listingState.fields}
          view={listingState.view}
          {filtersActive}
          onClearFilters={clearFilters}
        />
      {/if}
      {#if listing.loading && !listing.loaded}
        <div role="status" aria-label={t('printers.loading')} class={GRID}>
          {#each { length: 6 }, card (card)}
            <Card>
              <CardHeader>
                <Skeleton class="h-4 w-40" />
                <Skeleton class="h-3 w-20" />
              </CardHeader>
              <CardContent class="flex flex-col gap-4">
                <Skeleton class="h-10 w-full" />
                <Skeleton class="h-8 w-full" />
              </CardContent>
            </Card>
          {/each}
        </div>
      {:else if listing.error !== undefined}
        <Card>
          <CardContent>
            <EmptyState
              icon={TriangleAlertIcon}
              heading={t('printers.unreadable.heading')}
              headingLevel="h2"
              description={t('printers.unreadable.note')}
            />
          </CardContent>
        </Card>
      {:else if fleetIsEmpty}
        <Card>
          <CardContent>
            <EmptyState
              icon={InboxIcon}
              heading={t('printers.empty.heading')}
              headingLevel="h2"
              description={t('printers.empty.note')}
              action={addButton}
            />
          </CardContent>
        </Card>
      {:else}
        {#if listing.total === 0}
          <Card>
            <CardContent>
              {#if retired}
                <EmptyState
                  icon={InboxIcon}
                  heading={t('printers.retired.empty.heading')}
                  headingLevel="h2"
                  description={t('printers.retired.empty.note')}
                />
              {:else}
                <ListingNoMatch
                  heading={t('printers.filtered.heading')}
                  headingLevel="h2"
                  description={t('printers.filtered.note')}
                  onClear={clearSearchAndFilters}
                />
              {/if}
            </CardContent>
          </Card>
        {:else if listingState.view.value === 'table'}
          <PrintersListing
            rows={listingState.page}
            {shows}
            {rowEnd}
            sortField={shownField}
            sortOrder={shownOrder}
            onSort={{
              name: listing.sorts.some(({ field }) => field === 'name')
                ? (order: 'asc' | 'desc') => sortBy('name', order)
                : undefined,
              state: listing.sorts.some(({ field }) => field === 'state')
                ? (order: 'asc' | 'desc') => sortBy('state', order)
                : undefined,
            }}
          />
        {:else if listingState.view.value === 'frames'}
          <div class="@container/frames">
            <div
              class="frame-grid grid grid-cols-frames gap-6"
              {@attach measureFrameColumns}
            >
              {#each frameRows as row (row.id)}
                {@const feeds = cameras?.feedsFor?.(row.id)}
                <div
                  class="frame-group grid min-w-0 grid-cols-subgrid"
                  style:--camera-count={Math.max(1, feeds?.length ?? 1)}
                >
                  <PrinterFrame
                    {row}
                    cameras={feeds}
                    workspace={cameras?.workspace}
                    camera={feeds === undefined
                      ? cameras?.feedFor(row.id)
                      : undefined}
                    {rowEnd}
                  />
                </div>
              {/each}
            </div>
          </div>
        {:else}
          {@render cards(GRID)}
        {/if}

        {#if listingState.pager}
          <Pager {...listingState.pager} total={listing.total} />
        {/if}
      {/if}
    </div>
  </Card>

  {@render nearby?.()}
</div>

<style>
  .frame-group :global([data-slot='printer-frame']) {
    container-type: normal;
    grid-column: 1 / -1;
    display: grid;
    grid-template-columns: subgrid;
    grid-template-rows: 1fr auto auto;
    column-gap: inherit;
  }
  .frame-group :global([data-slot='printer-frame'] > *) {
    grid-column: 1 / -1;
  }
  .frame-group :global([data-slot='printer-frame-pictures']) {
    grid-template-columns: subgrid;
    gap: var(--spacing);
  }
  .frame-group
    :global([data-slot='printer-frame-pictures'][data-camera-group]) {
    gap: calc(var(--spacing) * 3);
  }
  .frame-group {
    grid-column: span
      min(
        var(--camera-count),
        max(
          1,
          round(
            down,
            (100cqi + var(--spacing) * 6) /
              (var(--container-camera-frame) + var(--spacing) * 6),
            1
          )
        )
      );
  }
</style>
