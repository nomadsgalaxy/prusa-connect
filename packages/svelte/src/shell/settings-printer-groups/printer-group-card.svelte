<!-- One printer group: its printers, and who holds which role on it. -->
<script lang="ts">
  import InboxIcon from '@lucide/svelte/icons/inbox';
  import PencilIcon from '@lucide/svelte/icons/pencil';
  import Trash2Icon from '@lucide/svelte/icons/trash-2';

  import type { GroupRole, PrinterGroup } from '../../data';
  import { t } from '../../i18n';
  import {
    Badge,
    Button,
    Card,
    CardAction,
    CardContent,
    CardHeader,
    CardTitle,
    Checkbox,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
  } from '../../primitives';
  import type { GroupPerson, GroupPrinter, PrinterGroupsSource } from './types';

  let {
    group,
    groups,
    printers,
    people,
    onRename,
    onDelete,
    onMakeDefault,
  }: {
    group: PrinterGroup;
    groups: PrinterGroupsSource;
    printers: readonly GroupPrinter[];
    people: readonly GroupPerson[];
    onRename: () => void;
    onDelete: () => void;
    onMakeDefault: () => void;
  } = $props();

  const NO_ROLE = '';

  const ROLE_KEY: Record<GroupRole, string> = {
    viewer: 'printerGroups.role.viewer',
    operator: 'printerGroups.role.operator',
    manager: 'printerGroups.role.manager',
  };

  const options = $derived(
    groups.roleNames.map((role) => ({ value: role, label: t(ROLE_KEY[role]) })),
  );

  const inside = $derived(new Set(group.devices));

  const roleOf = $derived(
    new Map(groups.roles(group.id).map((g) => [g.subject, g.relation])),
  );

  const holders = $derived(
    people.filter((person) => roleOf.has(person.subject)),
  );

  const others = $derived(
    people.filter((person) => !roleOf.has(person.subject)),
  );

  let adding = $state(NO_ROLE);

  const setRole = (subject: string, role: string): void => {
    void groups.setRole(
      group.id,
      subject,
      role === NO_ROLE ? undefined : (role as GroupRole),
    );
  };
</script>

<Card data-settings-panel>
  <CardHeader>
    <CardTitle class="flex items-center gap-2">
      <h3 class="contents">{group.name}</h3>
      {#if group.default}
        <Badge variant="secondary">{t('printerGroups.default')}</Badge>
      {/if}
    </CardTitle>
    <!-- Renaming, deleting and the default are the org admin's, not a group manager's. -->
    {#if group.manage}
      <CardAction class="flex flex-wrap gap-2">
        {#if group.default}
          <Button
            variant="secondary"
            size="md"
            disabled={groups.writing}
            onclick={() => {
              void groups.clearDefault(group.id);
            }}
          >
            <InboxIcon aria-hidden="true" />
            {t('printerGroups.clearDefault')}
          </Button>
        {:else}
          <Button
            variant="secondary"
            size="md"
            disabled={groups.writing}
            onclick={onMakeDefault}
          >
            <InboxIcon aria-hidden="true" />
            {t('printerGroups.makeDefault')}
          </Button>
        {/if}
        <Button
          variant="secondary"
          size="md"
          disabled={groups.writing}
          onclick={onRename}
        >
          <PencilIcon aria-hidden="true" />
          {t('printerGroups.rename')}
        </Button>
        {#if !group.default}
          <Button
            variant="secondary"
            size="md"
            disabled={groups.writing}
            onclick={onDelete}
          >
            <Trash2Icon aria-hidden="true" />
            {t('printerGroups.delete')}
          </Button>
        {/if}
      </CardAction>
    {/if}
  </CardHeader>

  <CardContent class="grid gap-6 @3xl/app-shell:grid-cols-2">
    {#if group.default && group.manage}
      <!-- Why this group has no Delete: a printer needs somewhere to land. -->
      <p class="col-span-full text-sm text-muted-foreground">
        {t('printerGroups.default.note')}
      </p>
    {/if}
    <section class="flex flex-col gap-2">
      <h4 class="text-sm font-medium">{t('printerGroups.printers')}</h4>
      {#if !group.administer}
        <!-- A reader who does not administer the group sees what is in it. -->
        <ul class="flex flex-col gap-2 text-sm">
          {#each printers.filter( (printer) => inside.has(printer.id) ) as printer (printer.id)}
            <li>{printer.name}</li>
          {/each}
        </ul>
      {:else if printers.length === 0}
        <p class="text-sm text-muted-foreground">
          {t('printerGroups.printers.none')}
        </p>
      {:else}
        <ul class="flex flex-col gap-2">
          {#each printers as printer (printer.id)}
            {@const id = `group-${group.id}-printer-${printer.id}`}
            <li class="flex items-center gap-2">
              <Checkbox
                {id}
                checked={inside.has(printer.id)}
                disabled={groups.writing}
                onCheckedChange={(checked: boolean) => {
                  void groups.place(group.id, printer.id, checked);
                }}
              />
              <Label for={id} variant="option">{printer.name}</Label>
            </li>
          {/each}
        </ul>
      {/if}
    </section>

    {#if group.administer}
      <section class="flex flex-col gap-2">
        <h4 class="text-sm font-medium">{t('printerGroups.people')}</h4>
        {#if holders.length === 0}
          <p class="text-sm text-muted-foreground">
            {t('printerGroups.people.none')}
          </p>
        {:else}
          <ul class="flex flex-col gap-2">
            {#each holders as person (person.subject)}
              <li class="flex items-center justify-between gap-2">
                <span class="min-w-0 truncate text-sm">{person.name}</span>
                <Select
                  value={roleOf.get(person.subject) ?? NO_ROLE}
                  items={options}
                  disabled={groups.writing}
                  onValueChange={(next: string) => {
                    setRole(person.subject, next);
                  }}
                >
                  <SelectTrigger
                    class="w-40"
                    aria-label={t('printerGroups.role.changeFor', {
                      name: person.name,
                    })}
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {#each options as option (option.value)}
                      <SelectItem value={option.value} label={option.label}>
                        {option.label}
                      </SelectItem>
                    {/each}
                  </SelectContent>
                </Select>
                <Button
                  variant="ghost"
                  size="md"
                  disabled={groups.writing}
                  aria-label={t('printerGroups.people.removeFor', {
                    name: person.name,
                  })}
                  onclick={() => {
                    setRole(person.subject, NO_ROLE);
                  }}
                >
                  <Trash2Icon aria-hidden="true" />
                </Button>
              </li>
            {/each}
          </ul>
        {/if}

        {#if others.length > 0}
          <Select
            value={adding}
            items={others.map((person) => ({
              value: person.subject,
              label: person.name,
            }))}
            disabled={groups.writing}
            onValueChange={(next: string) => {
              adding = NO_ROLE;
              setRole(next, 'viewer');
            }}
          >
            <SelectTrigger aria-label={t('printerGroups.people.add')}>
              <SelectValue placeholder={t('printerGroups.people.add')} />
            </SelectTrigger>
            <SelectContent>
              {#each others as person (person.subject)}
                <SelectItem value={person.subject} label={person.name}>
                  {person.name}
                </SelectItem>
              {/each}
            </SelectContent>
          </Select>
        {/if}
      </section>
    {/if}
  </CardContent>
</Card>
