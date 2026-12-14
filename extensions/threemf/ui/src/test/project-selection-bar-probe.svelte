<!--
  The selection bar of a project with copies ticked and one page button, in a
  space of a given width, for a test that measures where the parts of the bar
  land.
-->
<script lang="ts">
  import { Button } from '@prusa/connect-ui/primitives';
  import ProjectBrowsing from './project-browsing.svelte';
  import ProjectSelectionBar from '../project-view/project-selection-bar.svelte';
  import type { CopyRef, Project } from '../project-view/model';

  interface Props {
    project: Project;
    ticked: readonly CopyRef[];
    /** How wide the space the bar sits in is, in pixels. */
    width: number;
    /** The words of the page's button. */
    act: string;
  }

  const { project, ticked, width, act }: Props = $props();
</script>

<div data-part="space" style:width="{width}px">
  <ProjectBrowsing {project} {ticked}>
    <ProjectSelectionBar {project}>
      {#snippet acts()}
        <Button size="sm">{act}</Button>
      {/snippet}
    </ProjectSelectionBar>
  </ProjectBrowsing>
</div>
