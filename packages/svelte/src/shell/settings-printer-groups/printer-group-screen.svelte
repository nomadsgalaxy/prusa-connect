<!--
  One printer group: the printers in it, and who holds which role on it. The
  people are the same access rows the printer page and a person's page draw,
  so a role reads the same wherever it is shown.
-->
<script lang="ts">
  import LayersIcon from '@lucide/svelte/icons/layers';
  import PlusIcon from '@lucide/svelte/icons/plus';
  import PrinterIcon from '@lucide/svelte/icons/printer';
  import XIcon from '@lucide/svelte/icons/x';

  import type { GroupRole, NewPersonRole } from '../../data';
  import type { AccessChoice } from '../../domain';
  import { describeFault, t } from '../../i18n';
  import {
    Badge,
    Button,
    Card,
    CardAction,
    CardContent,
    CardDescription,
    CardHeader,
    CardTitle,
    DataRow,
    DetailHeader,
    EmptyState,
    FaultAlert,
    ListingNoMatch,
    ListingSearch,
    ListingSkeleton,
    ListingState,
    PageTrail,
    Label,
    Pager,
    PrinterIcon as PrinterArtwork,
    RowList,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    viewModes,
  } from '../../primitives';
  import AccessList from '../printer-access/access-list.svelte';
  import type { AccessRow } from '../printer-access/types';
  import { mayAdminister } from '../printer-detail/info/permission';
  import {
    printerArtworkOf,
    printerProductNameOf,
  } from '../printers/presentation';
  import { browserStore, matches } from '../settings-people/presentation';
  import AddPersonDialog from './add-person-dialog.svelte';
  import AddPrintersDialog from './add-printers-dialog.svelte';
  import {
    GROUP_ROLE_KEY,
    groupPeopleRowsOf,
    rolesBySubject,
  } from './presentation';
  import type { PrinterGroupScreenProps } from './types';

  let {
    group,
    groups,
    printers,
    people,
    self,
    groupsHref,
    printerHref,
    store = browserStore(),
  }: PrinterGroupScreenProps = $props();

  let printerSearch = $state('');
  let personSearch = $state('');
  let addingPrinters = $state(false);
  let addingPerson = $state(false);

  const uid = $props.id();
  const newPeopleId = `${uid}-new-people`;
  const newPeopleOptions = $derived([
    { value: 'none', label: t('printerGroups.newPeople.none') },
    ...groups.roleNames.map((value) => ({
      value,
      label: t(GROUP_ROLE_KEY[value]),
    })),
  ]);

  const inside = $derived(new Set(group?.devices ?? []));

  const members = $derived(
    printers.filter(
      (printer) =>
        inside.has(printer.id) &&
        matches(
          printerSearch,
          printer.name,
          printerProductNameOf(printer.model),
        ),
    ),
  );

  // Placing a printer takes administer on it as well as on the group.
  const addable = $derived(
    printers.filter(
      (printer) => !inside.has(printer.id) && mayAdminister(printer),
    ),
  );

  const grants = $derived(group === undefined ? [] : groups.roles(group.id));
  const held = $derived(rolesBySubject(grants));

  const personRows = $derived(
    group === undefined
      ? []
      : groupPeopleRowsOf(
          group,
          grants,
          people.filter((person) =>
            matches(personSearch, person.username, person.display_name),
          ),
          self,
          groups.writing,
        ),
  );

  const outsiders = $derived(
    people.filter((person) => !held.has(person.subject)),
  );

  const listingStore = {
    read: (key: string) => store.read(key),
    write: (key: string, value: string) => {
      store.write(key, value);
    },
  };

  const printerListing = new ListingState({
    id: 'printer-group-printers',
    fields: [],
    views: viewModes(['rows']),
    initialView: 'rows',
    store: listingStore,
    rows: () => members,
  });

  const peopleListing = new ListingState<AccessRow>({
    id: 'printer-group-people',
    fields: [],
    views: viewModes(['rows']),
    initialView: 'rows',
    store: listingStore,
    rows: () => personRows,
  });

  const waiting = $derived(!groups.loaded && groups.error === undefined);
  const refused = $derived(
    groups.error === undefined ? undefined : describeFault(groups.error),
  );
</script>

{#snippet titleAside()}
  {#if group?.default}
    <Badge variant="outline">{t('printerGroups.default')}</Badge>
  {/if}
{/snippet}

{#snippet addPrintersButton()}
  <Button
    size="md"
    disabled={groups.writing}
    onclick={() => {
      addingPrinters = true;
    }}
  >
    <PlusIcon aria-hidden="true" />
    {t('printerGroups.printers.add')}
  </Button>
{/snippet}

{#snippet addPersonButton()}
  <Button
    size="md"
    disabled={groups.writing}
    onclick={() => {
      addingPerson = true;
    }}
  >
    <PlusIcon aria-hidden="true" />
    {t('printerGroups.people.add')}
  </Button>
{/snippet}

<div class="mx-auto flex w-full max-w-7xl flex-col gap-section-gap">
  <PageTrail
    trail={[{ label: t('printerGroups.title'), href: groupsHref }]}
    page={group?.name ?? t('printerGroups.missing')}
  />

  {#if group === undefined && !waiting}
    <Card data-settings-panel>
      <CardContent>
        <EmptyState
          icon={LayersIcon}
          heading={refused?.title ?? t('printerGroups.missing')}
          headingLevel="h1"
          description={refused?.detail}
        />
      </CardContent>
    </Card>
  {:else}
    <DetailHeader
      title={group?.name ?? ''}
      loading={group === undefined}
      {titleAside}
    />

    {#if group !== undefined}
      {#if refused !== undefined}
        <FaultAlert fault={refused} />
      {/if}

      <Card data-settings-panel data-part="group-printers">
        <CardHeader>
          <CardTitle>
            <h2 class="contents">{t('printerGroups.printers')}</h2>
          </CardTitle>
          {#if group.administer && inside.size > 0}
            <CardAction>{@render addPrintersButton()}</CardAction>
          {/if}
        </CardHeader>
        <CardContent class="flex flex-col gap-4">
          <CardDescription>
            {t('printerGroups.printers.note', { name: group.name })}
            {#if group.default && group.manage}
              {t('printerGroups.default.note')}
            {/if}
          </CardDescription>

          {#if inside.size === 0}
            <EmptyState
              size="sm"
              icon={PrinterIcon}
              heading={t('printerGroups.printers.empty.heading')}
              headingLevel="h3"
              {...group.administer
                ? {
                    description: t('printerGroups.printers.empty.note'),
                    action: addPrintersButton,
                  }
                : {}}
            />
          {:else}
            <ListingSearch
              class="max-w-sm min-w-56"
              value={printerSearch}
              onValue={(next: string) => {
                printerSearch = next;
              }}
              label={t('printerGroups.printers.search')}
              placeholder={t('printerGroups.printers.search')}
            />
            {#if members.length === 0}
              <ListingNoMatch
                heading={t('printerGroups.noMatch.heading', {
                  search: printerSearch.trim(),
                })}
                headingLevel="h3"
                clearLabel={t('primitives.listing.clearSearch')}
                onClear={() => {
                  printerSearch = '';
                }}
              />
            {:else}
              <RowList>
                {#each printerListing.page as printer (printer.id)}
                  <DataRow
                    primary={printer.name}
                    {...printerHref === undefined
                      ? {}
                      : { href: printerHref(printer.id) }}
                    secondaryValues={[printerProductNameOf(printer.model)]}
                  >
                    {#snippet leading()}
                      <PrinterArtwork
                        model={printerArtworkOf(printer)}
                        reported={printer.model}
                        class="size-10 shrink-0"
                      />
                    {/snippet}
                    {#snippet actions()}
                      {#if group.administer}
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={groups.writing}
                          aria-label={t('printerGroups.printers.remove.label', {
                            name: printer.name,
                          })}
                          onclick={() => {
                            void groups.place(group.id, printer.id, false);
                          }}
                        >
                          <XIcon aria-hidden="true" />
                          {t('printerGroups.printers.remove')}
                        </Button>
                      {/if}
                    {/snippet}
                  </DataRow>
                {/each}
              </RowList>
              {#if printerListing.pager}
                <Pager {...printerListing.pager} total={printerListing.total} />
              {/if}
            {/if}
          {/if}
        </CardContent>
      </Card>

      <!-- The org admin, who chooses the default, sets what it gives new people. -->
      {#if group.default && group.manage}
        <Card data-settings-panel data-part="group-new-people">
          <CardHeader>
            <CardTitle>
              <h2 class="contents">{t('printerGroups.newPeople')}</h2>
            </CardTitle>
          </CardHeader>
          <CardContent class="flex flex-col gap-4">
            <CardDescription>
              {t('printerGroups.newPeople.note', { name: group.name })}
            </CardDescription>
            <div class="flex max-w-sm flex-col gap-2">
              <Label for={newPeopleId}
                >{t('printerGroups.newPeople.role')}</Label
              >
              <Select
                value={group.new_person_role}
                items={newPeopleOptions}
                disabled={groups.writing}
                onValueChange={(next: string) => {
                  // The options are the group roles and none, so the value is one of them.
                  void groups.setNewPersonRole(group.id, next as NewPersonRole);
                }}
              >
                <SelectTrigger id={newPeopleId}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {#each newPeopleOptions as option (option.value)}
                    <SelectItem value={option.value} label={option.label}>
                      {option.label}
                    </SelectItem>
                  {/each}
                </SelectContent>
              </Select>
            </div>
          </CardContent>
        </Card>
      {/if}

      <!-- Only an administrator of the group may read who holds a role on it. -->
      {#if group.administer}
        <AccessList
          settingsPanel
          title={t('printerGroups.people')}
          description={t('printerGroups.people.note', { name: group.name })}
          rows={peopleListing.page}
          {waiting}
          fault={undefined}
          search={personSearch}
          onSearch={(next: string) => {
            personSearch = next;
          }}
          searchLabel={t('printerGroups.people.search')}
          empty={{
            heading: t('printerGroups.people.empty.heading'),
            note: t('printerGroups.people.empty.note'),
          }}
          pager={peopleListing.pager === null
            ? undefined
            : { ...peopleListing.pager, total: peopleListing.total }}
          action={addPersonButton}
          onOn={(row: AccessRow, on: boolean) => {
            if (!on) void groups.setRole(group.id, row.subject, undefined);
          }}
          onChoice={(row: AccessRow, choice: AccessChoice) => {
            if (choice !== 'org') {
              void groups.setRole(group.id, row.subject, choice);
            }
          }}
        />
      {/if}
    {:else}
      <ListingSkeleton label={t('printerGroups.loading')} rows={3} />
    {/if}
  {/if}
</div>

{#if group !== undefined}
  <AddPrintersDialog
    open={addingPrinters}
    onOpenChange={(open: boolean) => {
      addingPrinters = open;
    }}
    name={group.name}
    printers={addable}
    busy={groups.writing}
    onAdd={(ids: string[]) => {
      void groups.add(group.id, ids);
    }}
  />

  <AddPersonDialog
    open={addingPerson}
    onOpenChange={(open: boolean) => {
      addingPerson = open;
    }}
    name={group.name}
    people={outsiders}
    roles={groups.roleNames}
    busy={groups.writing}
    onAdd={(subject: string, role: GroupRole) => {
      void groups.setRole(group.id, subject, role);
    }}
  />
{/if}
