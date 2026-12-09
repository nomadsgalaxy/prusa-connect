<!--
  The address printers dial: what the add-printer page writes into a printer's
  settings file. A person picks one of three kinds of answer: Automatic, which
  follows this server and stores nothing, one of the addresses the server holds,
  which is stored as the origin the server gives for it, or another address
  typed in. Addresses of virtual adapters and tunnels sit behind a disclosure,
  because a printer rarely reaches them. The choice is drawn from what the server holds, a click only
  selects, and one Save stores it once the server has applied it.

  An address set in the configuration file cannot be changed here, so the
  group is read-only.
-->
<script lang="ts">
  import {
    MAX_HOST_BYTES,
    printerAddressProblem,
    printerTarget,
    sameAddress,
  } from '../../domain/printer-address';
  import type { AddressProblem } from '../../domain/printer-address';
  import type { PrinterAddressState } from '../../data';
  import { describeFault, formatList, t } from '../../i18n';
  import {
    Badge,
    Button,
    Collapsible,
    CollapsibleContent,
    CollapsibleTrigger,
    FaultAlert,
    Input,
    Label,
    RadioGroup,
    RadioGroupItem,
    Skeleton,
  } from '../../primitives';
  import type { PrinterAddressSectionProps } from './types';

  type Host = PrinterAddressState['hosts'][number] & { origin: string };

  let { source, page }: PrinterAddressSectionProps = $props();

  const AUTOMATIC = 'automatic';
  const OTHER = 'other';
  const at = (host: Host): string => `at:${host.address}`;

  // What the person picked and typed, or undefined while the group shows what
  // the server holds.
  let chosen = $state<string | undefined>(undefined);
  let typedOther = $state<string | undefined>(undefined);
  let moreOpen = $state(false);

  const SOURCE: Readonly<
    Partial<Record<PrinterAddressState['source'], string>>
  > = {
    setup: 'settingsNetwork.printerAddress.source.setup',
    operator_file: 'settingsNetwork.printerAddress.source.operator_file',
  };

  const PROBLEM: Readonly<Record<AddressProblem, string>> = {
    origin: 'settingsNetwork.printerAddress.problem.origin',
    own: 'settingsNetwork.printerAddress.problem.own',
    long: 'settingsNetwork.printerAddress.problem.long',
  };

  const KIND: Readonly<Record<'virtual' | 'tunnel', string>> = {
    virtual: 'settingsNetwork.printerAddress.kind.virtual',
    tunnel: 'settingsNetwork.printerAddress.kind.tunnel',
  };

  const held = $derived(source.state);
  const readOnly = $derived(held?.source === 'operator_file');
  const stored = $derived(held?.address ?? '');

  // What printers are sent to when nothing is stored.
  const automatic = $derived(
    printerTarget({
      page,
      hosts: held?.hosts.map((host) => host.address) ?? [],
    }),
  );

  // Only a row the server gave an origin for is offered: without one the
  // server does not listen at that address.
  const hosts = $derived(
    (held?.hosts ?? []).filter((host): host is Host => !!host.origin),
  );
  const networks = $derived(hosts.filter((host) => host.kind === 'network'));
  const others = $derived(hosts.filter((host) => host.kind !== 'network'));
  const otherKinds = $derived(
    (['virtual', 'tunnel'] as const)
      .filter((kind) => others.some((host) => host.kind === kind))
      .map((kind) => t(KIND[kind])),
  );

  // The row a stored address belongs to: Automatic when none is stored, the
  // address the server holds when it matches one, and Other for the rest.
  const initial = $derived.by((): string => {
    if (held === undefined || stored === '') return AUTOMATIC;
    const match = hosts.find((host) => sameAddress(host.origin, stored));

    return match === undefined ? OTHER : at(match);
  });
  const selected = $derived(chosen ?? initial);
  const otherShown = $derived(typedOther ?? (initial === OTHER ? stored : ''));
  const typed = $derived(otherShown.trim());

  // What the selection stores, undefined when its row is no longer held.
  const wanted = $derived.by((): string | undefined => {
    if (selected === AUTOMATIC) return '';
    if (selected === OTHER) return typed;
    const host = hosts.find((one) => at(one) === selected);

    return host?.origin;
  });

  const changed = $derived(
    wanted !== undefined && !sameAddress(wanted, stored),
  );

  const problem = $derived(
    selected === OTHER ? printerAddressProblem(typed) : undefined,
  );
  const problemText = $derived(
    problem === undefined
      ? undefined
      : t(PROBLEM[problem], { max: MAX_HOST_BYTES }),
  );
  const canSave = $derived(
    !readOnly &&
      !source.saving &&
      changed &&
      problem === undefined &&
      !(selected === OTHER && typed === ''),
  );

  // A selected row inside the disclosure keeps it open.
  const moreShown = $derived(
    moreOpen || others.some((host) => at(host) === selected),
  );

  const sourceKey = $derived(
    held === undefined ? undefined : SOURCE[held.source],
  );

  const fault = $derived(
    source.error === undefined ? undefined : describeFault(source.error),
  );

  const id = $props.id();

  const save = async (event: SubmitEvent): Promise<void> => {
    event.preventDefault();
    if (!canSave || wanted === undefined) return;

    // A refused choice stays selected, so the person corrects it.
    if (await source.set(wanted)) {
      chosen = undefined;
      typedOther = undefined;
    }
  };
</script>

{#snippet row(host: Host)}
  {@const rowId = `${id}-${host.address}`}
  <div class="flex items-start gap-3" data-part="printer-address-row">
    <RadioGroupItem
      value={at(host)}
      id={rowId}
      class="mt-1"
      aria-describedby={`${rowId}-hint`}
    />
    <div class="flex min-w-0 flex-1 flex-col gap-0.5">
      <div class="flex items-baseline justify-between gap-3">
        <Label variant="option" for={rowId} class="font-mono">
          {host.origin}
        </Label>
        <span class="text-caption text-muted-foreground">{host.interface}</span>
      </div>
      <span id={`${rowId}-hint`} class="text-caption text-muted-foreground">
        {t('settingsNetwork.printerAddress.fixed.hint')}
      </span>
    </div>
  </div>
{/snippet}

<div
  class="flex flex-col gap-section-gap p-panel-padding-mobile @lg/pane:p-panel-padding"
  data-part="printer-address"
>
  <p class="max-w-3xl text-caption text-muted-foreground">
    {t('settingsNetwork.printerAddress.note')}
  </p>

  {#if !source.loaded && fault === undefined}
    <div
      aria-busy="true"
      aria-label={t('settingsNetwork.printerAddress.loading')}
    >
      <Skeleton class="h-10 w-full" />
    </div>
  {:else if held !== undefined}
    <form class="flex max-w-3xl flex-col gap-4" onsubmit={save}>
      <RadioGroup
        value={selected}
        onValueChange={(next: string) => {
          chosen = next;
        }}
        disabled={readOnly || source.saving}
        aria-label={t('settingsNetwork.printerAddress.heading')}
      >
        <div class="flex items-start gap-3" data-part="printer-address-row">
          <RadioGroupItem
            value={AUTOMATIC}
            id={`${id}-automatic`}
            class="mt-1"
            aria-describedby={`${id}-automatic-hint`}
          />
          <div class="flex min-w-0 flex-1 flex-col gap-0.5">
            <div class="flex items-center gap-2">
              <Label variant="option" for={`${id}-automatic`}>
                {t('settingsNetwork.printerAddress.auto.label')}
              </Label>
              <Badge variant="secondary" size="sm">
                {t('settingsNetwork.printerAddress.auto.badge')}
              </Badge>
            </div>
            <span
              id={`${id}-automatic-hint`}
              class="text-caption text-muted-foreground"
            >
              {automatic.reason === 'unreachable'
                ? t('settingsNetwork.printerAddress.unreachable')
                : t('settingsNetwork.printerAddress.auto.hint', {
                    address: automatic.origin.host,
                  })}
            </span>
          </div>
        </div>

        {#each networks as host (host.address)}
          {@render row(host)}
        {/each}

        {#if others.length > 0}
          <Collapsible
            open={moreShown}
            onOpenChange={(next: boolean) => {
              moreOpen = next;
            }}
            data-part="printer-address-more"
          >
            <CollapsibleTrigger variant="inline">
              {t('settingsNetwork.printerAddress.more', {
                count: others.length,
                kinds: formatList(otherKinds, 'unit'),
              })}
            </CollapsibleTrigger>
            <CollapsibleContent>
              <div class="flex flex-col gap-3 pt-3">
                {#each others as host (host.address)}
                  {@render row(host)}
                {/each}
              </div>
            </CollapsibleContent>
          </Collapsible>
        {/if}

        <div class="flex items-start gap-3" data-part="printer-address-row">
          <RadioGroupItem value={OTHER} id={`${id}-other`} class="mt-1" />
          <div class="flex min-w-0 flex-1 flex-col gap-1">
            <Label variant="option" for={`${id}-other`}>
              {t('settingsNetwork.printerAddress.other.label')}
            </Label>
            <Input
              value={otherShown}
              type="url"
              class="font-mono"
              spellcheck={false}
              autocomplete="off"
              placeholder={t(
                'settingsNetwork.printerAddress.other.placeholder',
              )}
              aria-label={t('settingsNetwork.printerAddress.other.label')}
              aria-invalid={problemText === undefined ? undefined : true}
              aria-describedby={problemText === undefined
                ? undefined
                : `${id}-other-error`}
              disabled={readOnly || source.saving}
              oninput={(event: Event & { currentTarget: HTMLInputElement }) => {
                typedOther = event.currentTarget.value;
                chosen = OTHER;
              }}
            />
            {#if problemText !== undefined}
              <!-- eslint-disable no-restricted-syntax -- announced like a field's own error; tests query it by role -->
              <p
                id={`${id}-other-error`}
                role="alert"
                class="text-caption text-destructive-text"
              >
                {problemText}
              </p>
              <!-- eslint-enable no-restricted-syntax -->
            {/if}
          </div>
        </div>
      </RadioGroup>

      {#if sourceKey !== undefined}
        <p class="text-caption text-muted-foreground" data-part="source">
          {t(sourceKey)}
        </p>
      {/if}

      {#if !readOnly}
        <div>
          <Button type="submit" disabled={!canSave}>
            {t('settingsNetwork.printerAddress.save')}
          </Button>
        </div>
      {/if}
    </form>
  {/if}

  <FaultAlert {fault} />
</div>
