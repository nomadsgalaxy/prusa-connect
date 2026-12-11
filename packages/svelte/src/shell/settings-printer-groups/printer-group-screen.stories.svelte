<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import PrinterGroupScreen from './printer-group-screen.svelte';
  import {
    fakeGroupsSource,
    groups,
    people,
    printers,
    readOnly,
    SUBJECT,
  } from './printer-groups.fixtures';

  const { Story } = defineMeta({
    title: 'Parts/Screen components/Printer Group',
    component: PrinterGroupScreen,
  });

  const common = {
    printers,
    people,
    self: SUBJECT,
    groupsHref: '#groups',
    printerHref: (id: string) => `#${id}`,
  };
</script>

<!-- A group with printers and people, the empty default, a reader who only sees it, the load and a group that is not there. -->

<Story name="With Printers And People" asChild>
  <PrinterGroupScreen
    group={groups[0]}
    groups={fakeGroupsSource(groups)}
    {...common}
  />
</Story>

<Story name="Empty Default" asChild>
  <PrinterGroupScreen
    group={groups[1]}
    groups={fakeGroupsSource(groups)}
    {...common}
  />
</Story>

<Story name="Not An Administrator" asChild>
  <PrinterGroupScreen
    group={readOnly[0]}
    groups={fakeGroupsSource(readOnly)}
    {...common}
  />
</Story>

<Story name="Loading" asChild>
  <PrinterGroupScreen
    group={undefined}
    groups={fakeGroupsSource([], { loading: true, loaded: false })}
    {...common}
  />
</Story>

<Story name="Missing" asChild>
  <PrinterGroupScreen
    group={undefined}
    groups={fakeGroupsSource(groups)}
    {...common}
  />
</Story>
