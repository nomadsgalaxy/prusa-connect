<!--
  Puts printers in one group. It lists only the printers the reader
  administers that are not in the group yet, with a search, as the print
  dialog lists its printers.
-->
<script lang="ts">
  import { SvelteSet } from 'svelte/reactivity';

  import type { Device } from '../../domain';
  import { t } from '../../i18n';
  import {
    Button,
    Checkbox,
    Dialog,
    DIALOG_BODY,
    DIALOG_SCROLLS,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
    Label,
    ListingSearch,
    PrinterGlyphIcon,
  } from '../../primitives';
  import { printerProductNameOf } from '../printers/presentation';
  import { matches } from '../settings-people/presentation';

  let {
    open,
    onOpenChange,
    name,
    printers,
    busy,
    onAdd,
  }: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    /** The group's name, for the title. */
    name: string;
    /** The printers that may be added. */
    printers: readonly Device[];
    busy: boolean;
    onAdd: (ids: string[]) => void;
  } = $props();

  const uid = $props.id();

  let query = $state('');
  const chosen = new SvelteSet<string>();

  const visible = $derived(
    printers.filter((printer) =>
      matches(query, printer.name, printerProductNameOf(printer.model)),
    ),
  );

  // A printer chosen and then searched away is still added.
  const picked = $derived(
    printers.filter((printer) => chosen.has(printer.id)).map((p) => p.id),
  );

  const shut = (next: boolean): void => {
    if (!next) {
      query = '';
      chosen.clear();
    }
    onOpenChange(next);
  };

  const submit = (event: SubmitEvent): void => {
    event.preventDefault();
    if (busy || picked.length === 0) return;
    onAdd(picked);
    shut(false);
  };
</script>

<Dialog {open} onOpenChange={shut}>
  <DialogContent class={DIALOG_SCROLLS}>
    <DialogHeader>
      <DialogTitle>{t('printerGroups.addPrinters.title', { name })}</DialogTitle
      >
      <DialogDescription
        >{t('printerGroups.addPrinters.note')}</DialogDescription
      >
    </DialogHeader>

    <form
      id={`${uid}-form`}
      data-slot="dialog-body"
      class={['flex flex-col gap-4', DIALOG_BODY]}
      onsubmit={submit}
    >
      {#if printers.length === 0}
        <p class="text-sm text-muted-foreground">
          {t('printerGroups.addPrinters.none')}
        </p>
      {:else}
        <ListingSearch
          value={query}
          onValue={(value: string) => {
            query = value;
          }}
          label={t('printerGroups.printers.search')}
          placeholder={t('printerGroups.printers.search')}
        />

        {#if visible.length === 0}
          <p class="text-sm text-muted-foreground">
            {t('printerGroups.noMatch.heading', { search: query.trim() })}
          </p>
        {/if}

        <div
          role="group"
          aria-label={t('printerGroups.printers')}
          class="flex flex-col gap-1"
        >
          {#each visible as printer (printer.id)}
            {@const id = `${uid}-${printer.id}`}
            <div class="flex items-center gap-3 rounded-sm p-2 hover:bg-accent">
              <Checkbox
                {id}
                checked={chosen.has(printer.id)}
                disabled={busy}
                onCheckedChange={(checked: boolean) => {
                  if (checked) chosen.add(printer.id);
                  else chosen.delete(printer.id);
                }}
              />
              <PrinterGlyphIcon aria-hidden="true" class="size-4 shrink-0" />
              <Label for={id} variant="option" class="min-w-0 flex-1 truncate">
                {printer.name}
              </Label>
              <span class="shrink-0 text-xs text-muted-foreground">
                {printerProductNameOf(printer.model)}
              </span>
            </div>
          {/each}
        </div>
      {/if}
    </form>

    <DialogFooter>
      <DialogClose>
        {#snippet child({ props })}
          <Button {...props} variant="secondary">
            {t('primitives.cancel')}
          </Button>
        {/snippet}
      </DialogClose>
      <Button
        type="submit"
        form={`${uid}-form`}
        disabled={busy || picked.length === 0}
      >
        {t('printerGroups.addPrinters.confirm', { count: picked.length })}
      </Button>
    </DialogFooter>
  </DialogContent>
</Dialog>
