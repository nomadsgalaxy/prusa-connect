<!--
  The printer page's Access card: every person on this server and what each
  may do on this printer. It is drawn only once the people were read, so a
  caller who may not list them gets no card rather than a card that says no.

  The lists are read when the card mounts and again when the tab comes back
  into view, since the server tells no one that a grant changed.
-->
<script lang="ts">
  import UserCheckIcon from '@lucide/svelte/icons/user-check';
  import { onMount } from 'svelte';

  import {
    type AccessChoice,
    hasOwner,
    nodeSubjectOf,
    offersClaim,
    orgRoleOf,
  } from '../../domain';
  import { formatList, t } from '../../i18n';
  import {
    Alert,
    AlertDescription,
    AlertTitle,
    Button,
    Label,
    ListingState,
    Switch,
    viewModes,
  } from '../../primitives';
  import { browserStore, matches } from '../settings-people/presentation';
  import AccessList from './access-list.svelte';
  import { peopleRowsOf } from './presentation';
  import type { AccessRow, PrinterAccessCardProps } from './types';

  let {
    deviceId,
    callerActions,
    people,
    grants,
    self,
    store = browserStore(),
    onOwned,
    parent,
    groups,
  }: PrinterAccessCardProps = $props();

  const switchId = $props.id();

  let search = $state('');

  const rows = $derived(
    peopleRowsOf(
      people.items.filter((account) =>
        matches(search, account.username, account.display_name),
      ),
      grants,
      deviceId,
      callerActions,
      self,
      groups === undefined
        ? undefined
        : (device: string, subject: string) => groups.reach(device, subject),
    ),
  );

  // A group whose roles this reader may not read would leave a row looking
  // weaker than it is, so the card says which groups it cannot see into.
  const hidden = $derived(
    groups?.unread(deviceId).map((group) => group.name) ?? [],
  );
  const groupsNote = $derived(
    hidden.length === 0
      ? undefined
      : t('printerAccess.groupsHidden', {
          groups: formatList(hidden, 'conjunction'),
        }),
  );

  const listing = new ListingState<AccessRow>({
    id: 'printer-access',
    fields: [],
    views: viewModes(['rows']),
    initialView: 'rows',
    store: {
      read: (key) => store.read(key),
      write: (key, value) => store.write(key, value),
    },
    rows: () => rows,
  });

  const shown = $derived(people.loaded && people.error === undefined);

  const callerOrgRole = $derived(
    orgRoleOf(people.items.find((account) => account.subject === self)?.role),
  );
  // The owner is read from the grants, so no claim is offered before they
  // were read: an unread list would look like a printer with no owner.
  const claimOffered = $derived(
    self !== undefined &&
      grants.loaded &&
      offersClaim(callerOrgRole, hasOwner(grants.grants, deviceId)),
  );
  const claiming = $derived(self !== undefined && grants.busy(deviceId, self));

  const claim = async (): Promise<void> => {
    if (self === undefined) return;
    if (await grants.claimOwnership(deviceId, self)) onOwned?.();
  };

  // The server above is let in by an operator grant written for it, and by
  // nothing it inherits, so the switch reads only what is written here.
  const parentSubject = $derived(
    parent === undefined ? undefined : nodeSubjectOf(parent),
  );
  const parentControls = $derived(
    parentSubject !== undefined &&
      grants.direct(deviceId, parentSubject).includes('operator'),
  );
  const setParentControl = (on: boolean): void => {
    if (parentSubject === undefined) return;
    void grants.setNodeControl(deviceId, parentSubject, on);
  };

  const reload = (): void => {
    void people.load();
    void grants.load();
    void groups?.load();
  };

  onMount(() => {
    reload();
    const onVisible = (): void => {
      if (document.visibilityState === 'visible') reload();
    };
    document.addEventListener('visibilitychange', onVisible);

    return () => {
      document.removeEventListener('visibilitychange', onVisible);
    };
  });
</script>

{#snippet noOwner()}
  <Alert variant="warning" role="status">
    <UserCheckIcon aria-hidden="true" />
    <AlertTitle>{t('printerAccess.noOwner.heading')}</AlertTitle>
    <AlertDescription class="flex flex-col items-start gap-3">
      {t('printerAccess.noOwner.note')}
      <Button variant="secondary" pending={claiming} onclick={claim}>
        {t('printerAccess.noOwner.claim')}
      </Button>
    </AlertDescription>
  </Alert>
{/snippet}

{#snippet parentControl(above: string, subject: string)}
  <div class="flex items-center gap-2" data-part="parent-control">
    <Switch
      id={switchId}
      size="sm"
      bind:checked={() => parentControls, setParentControl}
      disabled={!grants.loaded || grants.busy(deviceId, subject)}
    />
    <Label for={switchId}>
      {t('printerAccess.parentControl', { parent: above })}
    </Label>
  </div>
{/snippet}

{#snippet notices()}
  {#if parent !== undefined && parentSubject !== undefined}
    {@render parentControl(parent, parentSubject)}
  {/if}
  {#if claimOffered}
    {@render noOwner()}
  {/if}
  {#if groupsNote !== undefined}
    <p class="text-sm text-muted-foreground">{groupsNote}</p>
  {/if}
{/snippet}

{#if shown}
  <AccessList
    title={t('printerAccess.title')}
    description={t('printerAccess.description')}
    rows={listing.page}
    notice={claimOffered || parent !== undefined || groupsNote !== undefined
      ? notices
      : undefined}
    waiting={!grants.loaded && grants.error === undefined}
    fault={grants.error}
    {search}
    onSearch={(next: string) => {
      search = next;
    }}
    searchLabel={t('printerAccess.searchPeople')}
    empty={{
      heading: t('printerAccess.emptyPeople.heading'),
      note: t('printerAccess.emptyPeople.note'),
    }}
    pager={listing.pager === null
      ? undefined
      : { ...listing.pager, total: listing.total }}
    onOn={(row: AccessRow, on: boolean) => {
      void grants.setOn(
        row.deviceId,
        row.subject,
        row.orgRole,
        on,
        row.group?.role,
      );
    }}
    onChoice={(row: AccessRow, choice: AccessChoice) => {
      void grants.setChoice(row.deviceId, row.subject, choice);
    }}
  />
{/if}
