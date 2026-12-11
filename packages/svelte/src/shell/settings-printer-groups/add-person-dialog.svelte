<!--
  Gives one person a role on a group. The person and the role are picked
  together, so nobody is given a role they were not meant to get while the
  second choice is still to come.
-->
<script lang="ts">
  import type { Account, GroupRole } from '../../data';
  import { t } from '../../i18n';
  import {
    Button,
    Combobox,
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
  } from '../../primitives';
  import { displayNameOf } from '../printer-access/presentation';
  import { GROUP_ROLE_KEY } from './presentation';

  /** The role a person starts with, as Add person on People starts them. */
  const DEFAULT_ROLE: GroupRole = 'operator';

  let {
    open,
    onOpenChange,
    name,
    people,
    roles,
    busy,
    onAdd,
  }: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    /** The group's name, for the title. */
    name: string;
    /** The people who hold no role on the group yet. */
    people: readonly Account[];
    roles: readonly GroupRole[];
    busy: boolean;
    onAdd: (subject: string, role: GroupRole) => void;
  } = $props();

  const uid = $props.id();
  const personId = `${uid}-person`;
  const roleId = `${uid}-role`;

  let subject = $state<string | undefined>(undefined);
  let role = $state<GroupRole>(DEFAULT_ROLE);

  // The email first, as every access row leads with it, then the name.
  const items = $derived(
    people.map((person) => {
      const display = displayNameOf(person);

      return {
        value: person.subject,
        label:
          display === person.username
            ? person.username
            : `${person.username} · ${display}`,
      };
    }),
  );

  const options = $derived(
    roles.map((value) => ({ value, label: t(GROUP_ROLE_KEY[value]) })),
  );

  const shut = (next: boolean): void => {
    if (!next) {
      subject = undefined;
      role = DEFAULT_ROLE;
    }
    onOpenChange(next);
  };

  const submit = (event: SubmitEvent): void => {
    event.preventDefault();
    if (busy || subject === undefined) return;
    onAdd(subject, role);
    shut(false);
  };
</script>

<Dialog {open} onOpenChange={shut}>
  <DialogContent>
    <form class="flex flex-col gap-4" onsubmit={submit}>
      <DialogHeader>
        <DialogTitle>{t('printerGroups.addPeople.title', { name })}</DialogTitle
        >
        <DialogDescription>
          {t('printerGroups.addPeople.note')}
        </DialogDescription>
      </DialogHeader>

      {#if people.length === 0}
        <p class="text-sm text-muted-foreground">
          {t('printerGroups.addPeople.none')}
        </p>
      {:else}
        <div class="flex flex-col gap-2">
          <Label for={personId}>{t('printerGroups.addPeople.person')}</Label>
          <Combobox
            id={personId}
            {items}
            value={subject}
            onPick={(next: string | undefined) => {
              subject = next;
            }}
            label={t('printerGroups.addPeople.person')}
            placeholder={t('printerGroups.addPeople.placeholder')}
          />
        </div>
        <div class="flex flex-col gap-2">
          <Label for={roleId}>{t('printerGroups.addPeople.role')}</Label>
          <Select
            value={role}
            items={options}
            onValueChange={(next: string) => {
              // The options are built from `roles`, so the value is one of them.
              role = next as GroupRole;
            }}
          >
            <SelectTrigger id={roleId}>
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
        </div>
      {/if}

      <DialogFooter>
        <DialogClose>
          {#snippet child({ props })}
            <Button {...props} variant="secondary">
              {t('primitives.cancel')}
            </Button>
          {/snippet}
        </DialogClose>
        <Button type="submit" disabled={busy || subject === undefined}>
          {t('printerGroups.addPeople.confirm')}
        </Button>
      </DialogFooter>
    </form>
  </DialogContent>
</Dialog>
