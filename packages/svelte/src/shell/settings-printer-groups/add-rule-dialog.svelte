<!--
  Writes one sign-in rule: a group at the identity provider, the role it
  gives, and where. The role and the printer group are picked together, so a
  rule is never written half chosen.
-->
<script lang="ts">
  import type { PrinterGroup, SignInRole, SignInRuleDraft } from '../../data';
  import { SIGN_IN_ROLES } from '../../data';
  import { t } from '../../i18n';
  import {
    Button,
    Checkbox,
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
    Input,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
  } from '../../primitives';
  import { SIGN_IN_ROLE_KEY } from './presentation';

  /** The core refuses a provider group name over this many characters. */
  const MAXIMUM_GROUP = 256;

  /** The role a rule starts with: the one that can do least. */
  const DEFAULT_ROLE: SignInRole = 'viewer';

  let {
    open,
    onOpenChange,
    groups,
    busy,
    onAdd,
  }: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    /** The printer groups a rule may give a role on. */
    groups: readonly PrinterGroup[];
    busy: boolean;
    onAdd: (draft: SignInRuleDraft) => void;
  } = $props();

  const uid = $props.id();

  let idpGroup = $state('');
  let role = $state<SignInRole>(DEFAULT_ROLE);
  let deviceGroup = $state<string | undefined>(undefined);
  let auto = $state(false);

  const roles = SIGN_IN_ROLES.map((value) => ({
    value,
    label: t(SIGN_IN_ROLE_KEY[value]),
  }));

  const places = $derived(
    groups.map((group) => ({ value: group.id, label: group.name })),
  );

  const tooLong = $derived(idpGroup.trim().length > MAXIMUM_GROUP);
  const ready = $derived(
    !busy && !tooLong && (role === 'admin' || deviceGroup !== undefined),
  );

  const shut = (next: boolean): void => {
    if (!next) {
      idpGroup = '';
      role = DEFAULT_ROLE;
      deviceGroup = undefined;
      auto = false;
    }
    onOpenChange(next);
  };

  const submit = (event: SubmitEvent): void => {
    event.preventDefault();
    if (!ready) return;
    onAdd({ idpGroup, role, deviceGroup: deviceGroup ?? '', auto });
    shut(false);
  };
</script>

<Dialog {open} onOpenChange={shut}>
  <DialogContent>
    <form class="flex flex-col gap-4" onsubmit={submit}>
      <DialogHeader>
        <DialogTitle>{t('signInRules.add.title')}</DialogTitle>
        <DialogDescription>{t('signInRules.add.note')}</DialogDescription>
      </DialogHeader>

      <div class="flex flex-col gap-2">
        <Label for="{uid}-idp">{t('signInRules.idpGroup')}</Label>
        <Input
          id="{uid}-idp"
          autocomplete="off"
          spellcheck="false"
          placeholder={t('signInRules.add.idpPlaceholder')}
          aria-invalid={tooLong}
          aria-describedby="{uid}-idp-note"
          value={idpGroup}
          oninput={(event: Event & { currentTarget: HTMLInputElement }) => {
            idpGroup = event.currentTarget.value;
          }}
        />
        <p id="{uid}-idp-note" class="text-sm text-muted-foreground">
          {tooLong
            ? t('signInRules.add.tooLong', { max: MAXIMUM_GROUP })
            : t('signInRules.add.idpNote')}
        </p>
      </div>

      <div class="flex flex-col gap-2">
        <Label for="{uid}-role">{t('signInRules.role')}</Label>
        <Select
          value={role}
          items={roles}
          onValueChange={(next: string) => {
            // The options are SIGN_IN_ROLES, so the value is one of them.
            role = next as SignInRole;
          }}
        >
          <SelectTrigger id="{uid}-role">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {#each roles as option (option.value)}
              <SelectItem value={option.value} label={option.label}>
                {option.label}
              </SelectItem>
            {/each}
          </SelectContent>
        </Select>
      </div>

      {#if role === 'admin'}
        <p class="text-sm text-muted-foreground">
          {t('signInRules.add.adminNote')}
        </p>
      {:else}
        <div class="flex flex-col gap-2">
          <Label for="{uid}-group">{t('signInRules.deviceGroup')}</Label>
          <Select
            value={deviceGroup ?? ''}
            items={places}
            onValueChange={(next: string) => {
              deviceGroup = next === '' ? undefined : next;
            }}
          >
            <SelectTrigger id="{uid}-group">
              <SelectValue
                placeholder={t('signInRules.add.groupPlaceholder')}
              />
            </SelectTrigger>
            <SelectContent>
              {#each places as option (option.value)}
                <SelectItem value={option.value} label={option.label}>
                  {option.label}
                </SelectItem>
              {/each}
            </SelectContent>
          </Select>
        </div>
      {/if}

      <div class="flex items-start gap-2">
        <Checkbox id="{uid}-auto" bind:checked={auto} />
        <div class="flex flex-col gap-1">
          <Label for="{uid}-auto" variant="option">
            {t('signInRules.add.auto')}
          </Label>
          <p class="text-sm text-muted-foreground">
            {t('signInRules.add.autoNote')}
          </p>
        </div>
      </div>

      <DialogFooter>
        <DialogClose>
          {#snippet child({ props })}
            <Button {...props} variant="secondary">
              {t('primitives.cancel')}
            </Button>
          {/snippet}
        </DialogClose>
        <Button type="submit" disabled={!ready}>
          {t('signInRules.add.confirm')}
        </Button>
      </DialogFooter>
    </form>
  </DialogContent>
</Dialog>
