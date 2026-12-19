<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import {
    denied,
    fakeGroupsSource,
    fakeRulesSource,
    groups,
    managed,
    people,
  } from './printer-groups.fixtures';
  import SettingsPrinterGroupsScreen from './settings-printer-groups-screen.svelte';

  const { Story } = defineMeta({
    title: 'Parts/Screen components/Settings Printer Groups',
    component: SettingsPrinterGroupsScreen,
  });

  const groupHref = (id: string): string => `#${id}`;
</script>

<!-- The groups, the org admin's sign-in rules with and without a groups claim, a group manager's view, the load, a server with none yet and a read that was refused. -->

<Story name="Listing" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource(groups)}
    {people}
    {groupHref}
  />
</Story>

<Story name="Sign-in Rules" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource(groups)}
    {people}
    {groupHref}
    rules={fakeRulesSource()}
  />
</Story>

<Story name="Sign-in Rules Without Claim" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource(groups)}
    {people}
    {groupHref}
    rules={fakeRulesSource([], { reviews: [], groupsClaim: '' })}
  />
</Story>

<Story name="Group Manager" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource(managed)}
    {people}
    {groupHref}
  />
</Story>

<Story name="Loading" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource([], { loading: true, loaded: false })}
    {people}
    {groupHref}
  />
</Story>

<Story name="Empty" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource([])}
    {people}
    {groupHref}
  />
</Story>

<Story name="Refused" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource([], { loaded: false, error: denied })}
    {people}
    {groupHref}
  />
</Story>
