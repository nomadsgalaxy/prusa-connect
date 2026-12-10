<!--
  A module's live view that names its camera when it stops the stream, as a
  camera module's view does: it reads the camera while the page tears it down.
-->
<script lang="ts">
  import { onDestroy } from 'svelte';

  import { stopped } from './teardown-log';

  let { camera }: { camera: string } = $props();

  onDestroy(() => {
    stopped.push(camera);
  });
</script>

<div data-part="teardown-live">live {camera}</div>
