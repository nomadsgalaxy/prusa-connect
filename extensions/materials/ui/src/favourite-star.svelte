<!--
  The star that marks a material as a favourite: an outline star, and a solid
  orange one for a favourite. The button has no fill of its own, and
  `aria-pressed` tells a screen reader which it is.
-->
<script lang="ts">
  import StarIcon from '@lucide/svelte/icons/star';
  import { Button } from '@prusa/connect-ui/primitives';
  import type { ClassValue } from 'svelte/elements';

  let {
    on,
    label,
    disabled,
    onpress,
    size = 'icon-sm',
    class: className,
  }: {
    on: boolean;
    label: string;
    disabled: boolean;
    /** Takes the state the press asks for. */
    onpress: (on: boolean) => void;
    size?: 'icon-sm' | 'icon-md';
    class?: ClassValue;
  } = $props();
</script>

<Button
  variant="ghost"
  {size}
  class={className}
  {label}
  aria-pressed={on}
  {disabled}
  onclick={() => onpress(!on)}
>
  <StarIcon
    aria-hidden="true"
    data-part="star"
    data-state={on ? 'on' : 'off'}
    class={[
      'size-4',
      on &&
        'fill-current text-(--color-orange-light-9) dark:text-(--color-orange-dark-9)',
    ]}
  />
</Button>
