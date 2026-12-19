<!--
  Sign-in groups: a group at the identity provider gives a role on a printer
  group, or admin of the org. Each sign-in brings a person's rule-made roles in
  line with their groups, and never touches a role given by hand. A rule that
  is not automatic waits here for the admin to approve each person it matched.
-->
<script lang="ts">
  import CheckIcon from '@lucide/svelte/icons/check';
  import InfoIcon from '@lucide/svelte/icons/info';
  import PlusIcon from '@lucide/svelte/icons/plus';
  import RotateCcwIcon from '@lucide/svelte/icons/rotate-ccw';
  import Trash2Icon from '@lucide/svelte/icons/trash-2';
  import UsersIcon from '@lucide/svelte/icons/users';
  import XIcon from '@lucide/svelte/icons/x';

  import type {
    Account,
    PrinterGroup,
    SignInRule,
    SignInRuleDraft,
  } from '../../data';
  import { describeFault, t } from '../../i18n';
  import {
    Alert,
    AlertDescription,
    AlertTitle,
    Badge,
    Button,
    Card,
    CardAction,
    CardContent,
    CardDescription,
    CardHeader,
    CardTitle,
    Collapsible,
    CollapsibleContent,
    CollapsibleTrigger,
    ConfirmDialog,
    DataRow,
    EmptyState,
    FaultAlert,
    RowList,
    Switch,
    Table,
    TableBody,
    TableCaption,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
  } from '../../primitives';
  import AddRuleDialog from './add-rule-dialog.svelte';
  import { reviewedNameOf, ruleGivesOf } from './presentation';
  import type { SignInRulesSource } from './types';

  let {
    rules,
    groups,
    people,
  }: {
    rules: SignInRulesSource;
    /** The printer groups, to name where a rule's role is. */
    groups: readonly PrinterGroup[];
    /** Every person on this server, to name who a review is about. */
    people: readonly Account[];
  } = $props();

  let adding = $state(false);
  let deleting = $state<SignInRule | undefined>(undefined);

  const pending = $derived(
    rules.reviews.filter((review) => review.state === 'pending'),
  );

  const decided = $derived(
    rules.reviews.filter((review) => review.state !== 'pending'),
  );

  const refused = $derived(
    rules.error === undefined ? undefined : describeFault(rules.error),
  );

  const groupOf = (rule: SignInRule): string =>
    rule.idp_group === '' ? t('signInRules.catchAll') : rule.idp_group;
</script>

{#snippet addButton()}
  <Button
    size="md"
    disabled={rules.writing}
    onclick={() => {
      adding = true;
    }}
  >
    <PlusIcon aria-hidden="true" />
    {t('signInRules.add')}
  </Button>
{/snippet}

<Card data-settings-panel data-part="sign-in-rules">
  <CardHeader>
    <CardTitle>
      <h2 class="contents">{t('signInRules.title')}</h2>
    </CardTitle>
    {#if rules.items.length > 0}
      <CardAction>{@render addButton()}</CardAction>
    {/if}
  </CardHeader>

  <CardContent class="flex flex-col gap-4">
    <CardDescription>{t('signInRules.note')}</CardDescription>

    {#if refused !== undefined}
      <FaultAlert fault={refused} />
    {/if}

    {#if rules.groupsClaim === '' && !rules.groupsFromLDAP}
      <Alert variant="info" data-part="no-claim">
        <InfoIcon aria-hidden="true" />
        <AlertTitle>{t('signInRules.noClaim.title')}</AlertTitle>
        <AlertDescription>{t('signInRules.noClaim.note')}</AlertDescription>
      </Alert>
    {/if}

    {#if pending.length > 0}
      <section class="flex flex-col gap-2" data-part="reviews">
        <h3 class="text-sm font-medium">
          {t('signInRules.reviews', { count: pending.length })}
        </h3>
        <ul class="flex flex-col divide-y rounded-md border">
          {#each pending as review (review.principal + review.rule_id)}
            {@const rule = rules.items.find(
              (item) => item.id === review.rule_id,
            )}
            {@const name = reviewedNameOf(review.principal, people)}
            <li
              class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-3 py-2"
            >
              <div class="flex min-w-0 flex-col">
                <span class="font-medium">{name}</span>
                {#if rule !== undefined}
                  <span class="text-sm text-muted-foreground">
                    {t('signInRules.review.match', {
                      group: groupOf(rule),
                      gives: ruleGivesOf(rule, groups),
                    })}
                  </span>
                {/if}
              </div>
              <div class="flex gap-2">
                <Button
                  size="sm"
                  variant="secondary"
                  disabled={rules.writing}
                  aria-label={t('signInRules.review.reject.label', { name })}
                  onclick={() => void rules.review(review, false)}
                >
                  <XIcon aria-hidden="true" />
                  {t('signInRules.review.reject')}
                </Button>
                <Button
                  size="sm"
                  disabled={rules.writing}
                  aria-label={t('signInRules.review.approve.label', { name })}
                  onclick={() => void rules.review(review, true)}
                >
                  <CheckIcon aria-hidden="true" />
                  {t('signInRules.review.approve')}
                </Button>
              </div>
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    {#if decided.length > 0}
      <!-- A decision already made is rarely changed, so the list stays shut until asked. -->
      <Collapsible data-part="decided">
        <CollapsibleTrigger variant="inline">
          {t('signInRules.decided', { count: decided.length })}
        </CollapsibleTrigger>
        <CollapsibleContent>
          <ul class="mt-2 flex flex-col divide-y rounded-md border">
            {#each decided as review (review.principal + review.rule_id)}
              {@const rule = rules.items.find(
                (item) => item.id === review.rule_id,
              )}
              {@const name = reviewedNameOf(review.principal, people)}
              {@const approved = review.state === 'approved'}
              <li
                class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-3 py-2"
              >
                <div class="flex min-w-0 flex-col">
                  <span class="flex items-center gap-2 font-medium">
                    {name}
                    <Badge variant="outline">
                      {t(
                        approved
                          ? 'signInRules.state.approved'
                          : 'signInRules.state.rejected',
                      )}
                    </Badge>
                  </span>
                  {#if rule !== undefined}
                    <span class="text-sm text-muted-foreground">
                      {t('signInRules.review.match', {
                        group: groupOf(rule),
                        gives: ruleGivesOf(rule, groups),
                      })}
                    </span>
                  {/if}
                </div>
                {#if approved}
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={rules.writing}
                    aria-label={t('signInRules.review.revoke.label', { name })}
                    onclick={() => void rules.review(review, false)}
                  >
                    <RotateCcwIcon aria-hidden="true" />
                    {t('signInRules.review.revoke')}
                  </Button>
                {:else}
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={rules.writing}
                    aria-label={t('signInRules.review.approve.label', { name })}
                    onclick={() => void rules.review(review, true)}
                  >
                    <CheckIcon aria-hidden="true" />
                    {t('signInRules.review.approve')}
                  </Button>
                {/if}
              </li>
            {/each}
          </ul>
        </CollapsibleContent>
      </Collapsible>
    {/if}

    {#if rules.items.length === 0}
      <EmptyState
        icon={UsersIcon}
        heading={t('signInRules.empty.heading')}
        headingLevel="h3"
        description={t('signInRules.empty.note')}
        action={addButton}
      />
    {:else}
      <div class="@container/rules">
        <div class="hidden @[36rem]/rules:block">{@render table()}</div>
        <div class="@[36rem]/rules:hidden">{@render stacked()}</div>
      </div>
    {/if}
  </CardContent>
</Card>

{#snippet autoSwitch(rule: SignInRule)}
  <Switch
    size="sm"
    aria-label={t('signInRules.auto.label', { group: groupOf(rule) })}
    checked={rule.auto}
    disabled={rules.writing}
    onCheckedChange={(next: boolean) => {
      void rules.setAuto(rule.id, next);
    }}
  />
{/snippet}

{#snippet deleteButton(rule: SignInRule)}
  <Button
    size="icon-sm"
    variant="ghost"
    disabled={rules.writing}
    label={t('signInRules.delete.label', { group: groupOf(rule) })}
    onclick={() => {
      deleting = rule;
    }}
  >
    <Trash2Icon aria-hidden="true" />
  </Button>
{/snippet}

{#snippet table()}
  <Table>
    <TableCaption class="sr-only">{t('signInRules.caption')}</TableCaption>
    <TableHeader>
      <TableRow>
        <TableHead>{t('signInRules.idpGroup')}</TableHead>
        <TableHead>{t('signInRules.gives.head')}</TableHead>
        <TableHead>{t('signInRules.auto')}</TableHead>
        <TableHead class="sr-only">{t('printerGroups.actions')}</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>
      {#each rules.items as rule (rule.id)}
        <TableRow>
          <TableCell>
            {#if rule.idp_group === ''}
              <span class="flex items-center gap-2">
                {t('signInRules.catchAll')}
                <Badge variant="outline">{t('signInRules.default')}</Badge>
              </span>
            {:else}
              <span class="font-mono text-sm">{rule.idp_group}</span>
            {/if}
          </TableCell>
          <TableCell>{ruleGivesOf(rule, groups)}</TableCell>
          <TableCell>{@render autoSwitch(rule)}</TableCell>
          <TableCell class="text-right">{@render deleteButton(rule)}</TableCell>
        </TableRow>
      {/each}
    </TableBody>
  </Table>
{/snippet}

<!-- Narrow, each rule is a row: what it gives under its group, and Automatic beside the delete. -->
{#snippet stacked()}
  <RowList>
    {#each rules.items as rule (rule.id)}
      <DataRow
        primary={groupOf(rule)}
        wrapValues
        secondaryValues={[
          rule.idp_group === '' && t('signInRules.default'),
          ruleGivesOf(rule, groups),
        ]}
      >
        {#snippet actions()}
          <span class="flex items-center gap-2">
            <span class="text-sm text-muted-foreground" aria-hidden="true"
              >{t('signInRules.auto')}</span
            >
            {@render autoSwitch(rule)}
            {@render deleteButton(rule)}
          </span>
        {/snippet}
      </DataRow>
    {/each}
  </RowList>
{/snippet}

<AddRuleDialog
  open={adding}
  onOpenChange={(open: boolean) => {
    adding = open;
  }}
  {groups}
  busy={rules.writing}
  onAdd={(draft: SignInRuleDraft) => void rules.create(draft)}
/>

{#if deleting !== undefined}
  <ConfirmDialog
    open
    onOpenChange={(open: boolean) => {
      if (!open) deleting = undefined;
    }}
    title={t('signInRules.delete.title', { group: groupOf(deleting) })}
    description={t('signInRules.delete.note')}
    confirmLabel={t('printerGroups.delete')}
    onConfirm={() => {
      if (deleting !== undefined) void rules.remove(deleting.id);
      deleting = undefined;
    }}
  />
{/if}
