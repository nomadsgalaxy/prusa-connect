<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import {
    denied,
    fakeGroupsSource,
    groups,
    people,
    printers,
    readOnly,
  } from './printer-groups.fixtures';
  import SettingsPrinterGroupsScreen from './settings-printer-groups-screen.svelte';

  const { Story } = defineMeta({
    title: 'Parts/Screen components/Settings Printer Groups',
    component: SettingsPrinterGroupsScreen,
  });
</script>

<!-- The groups, a reader who only sees them, the load, a server with none yet and a read that was refused. -->

<Story name="Listing" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource(groups)}
    {printers}
    {people}
  />
</Story>

<Story name="Not An Administrator" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource(readOnly)}
    {printers}
    {people}
  />
</Story>

<Story name="Loading" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource([], { loading: true, loaded: false })}
    {printers}
    {people}
  />
</Story>

<Story name="Empty" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource([])}
    {printers}
    {people}
  />
</Story>

<Story name="Refused" asChild>
  <SettingsPrinterGroupsScreen
    groups={fakeGroupsSource([], { loaded: false, error: denied })}
    {printers}
    {people}
  />
</Story>
