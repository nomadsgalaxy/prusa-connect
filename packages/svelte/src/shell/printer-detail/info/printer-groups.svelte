<!--
  The printer groups this printer is in, drawn as the tags block draws tags,
  and the controls that put it in a group or take it out. Only groups the
  reader administers are offered, because the server refuses the others.
-->
<script lang="ts">
  import XIcon from '@lucide/svelte/icons/x';

  import { t } from '../../../i18n';
  import {
    Badge,
    Button,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
  } from '../../../primitives';
  import type { PrinterGroupsPort } from './types';

  let {
    deviceId,
    groups,
    editable,
  }: {
    deviceId: string;
    groups: PrinterGroupsPort;
    /** The reader administers the printer, which placing it takes. */
    editable: boolean;
  } = $props();

  const inside = $derived(groups.groupsOf(deviceId));

  const offered = $derived(
    editable
      ? groups.items
          .filter(
            (group) =>
              group.administer && !(group.devices ?? []).includes(deviceId),
          )
          .map((group) => ({ value: group.id, label: group.name }))
      : [],
  );

  // The select only starts a write; it never holds a value of its own.
  let picked = $state('');
</script>

<ul class="flex flex-wrap items-center gap-2">
  {#if inside.length === 0}
    <li class="text-sm text-muted-foreground">
      {t('printerDetailInfo.groups.none')}
    </li>
  {:else}
    {#each inside as group (group.id)}
      <li class="flex items-center gap-1">
        <Badge variant="outline">{group.name}</Badge>
        {#if editable && group.administer}
          <Button
            variant="ghost"
            size="icon-sm"
            disabled={groups.writing}
            label={t('printerDetailInfo.groups.remove', { group: group.name })}
            onclick={() => {
              void groups.place(group.id, deviceId, false);
            }}
          >
            <XIcon aria-hidden="true" />
          </Button>
        {/if}
      </li>
    {/each}
  {/if}
  {#if offered.length > 0}
    <li>
      <Select
        value={picked}
        items={offered}
        disabled={groups.writing}
        onValueChange={(next: string) => {
          picked = '';
          if (next !== '') void groups.place(next, deviceId, true);
        }}
      >
        <SelectTrigger size="sm" aria-label={t('printerDetailInfo.groups.add')}>
          <SelectValue placeholder={t('printerDetailInfo.groups.add')} />
        </SelectTrigger>
        <SelectContent>
          {#each offered as option (option.value)}
            <SelectItem value={option.value} label={option.label}>
              {option.label}
            </SelectItem>
          {/each}
        </SelectContent>
      </Select>
    </li>
  {/if}
</ul>
