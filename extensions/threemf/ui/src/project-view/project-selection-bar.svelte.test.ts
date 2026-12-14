import { describe, expect, it } from 'vitest';
import { render } from 'vitest-browser-svelte';

import { manyBeds, multibed } from '../test/project-fixtures';
import ProjectSelectionBarProbe from '../test/project-selection-bar-probe.svelte';
import type { CopyRef } from './model';

const allCopies = (project: typeof manyBeds): CopyRef[] =>
  project.objects.flatMap((object, o) =>
    object.instances.map((_, i) => ({ object: o, instance: i })),
  );

const parts = (container: HTMLElement) => {
  const space = container.querySelector('[data-part="space"]');
  const bar = space?.querySelector(
    '[data-slot="project-selection-bar"]',
  )?.firstElementChild;
  const beds = bar?.querySelector('span[title]');
  const act = [...(bar?.querySelectorAll('button') ?? [])].find((button) =>
    button.textContent.includes('Print'),
  );
  if (
    !(space instanceof HTMLElement) ||
    !(bar instanceof HTMLElement) ||
    !(beds instanceof HTMLElement) ||
    act === undefined
  ) {
    throw new Error('the selection bar is not drawn');
  }

  return { space, bar, beds, act };
};

describe('ProjectSelectionBar layout', () => {
  it('keeps the page buttons beside the beds when the row has room', async () => {
    const { container } = await render(ProjectSelectionBarProbe, {
      props: {
        project: multibed,
        ticked: [{ object: 0, instance: 0 }],
        width: 960,
        act: 'Print 1',
      },
    });
    const { bar, act } = parts(container);
    const box = bar.getBoundingClientRect();
    const from = act.getBoundingClientRect().left - box.left;

    // Beside the list of beds, in the first half of the row. A list that grew
    // over the free space would push it to the far edge, next to Clear.
    expect(from).toBeLessThan(box.width / 2);
  });

  it.each([320, 360])(
    'keeps a long list of beds inside the bar at %ipx',
    async (width) => {
      const { container } = await render(ProjectSelectionBarProbe, {
        props: {
          project: manyBeds,
          ticked: allCopies(manyBeds),
          width,
          act: 'Print 12',
        },
      });
      const { bar, beds, act } = parts(container);
      const box = bar.getBoundingClientRect();

      expect(bar.scrollWidth).toBeLessThanOrEqual(bar.clientWidth + 1);
      expect(beds.getBoundingClientRect().right).toBeLessThanOrEqual(
        box.right + 0.5,
      );
      expect(act.getBoundingClientRect().right).toBeLessThanOrEqual(
        box.right + 0.5,
      );
      expect(act.getBoundingClientRect().bottom).toBeLessThanOrEqual(
        box.bottom + 0.5,
      );
      // Shortened with an ellipsis, on a row above the Print button.
      expect(beds.scrollWidth).toBeGreaterThan(beds.clientWidth);
      expect(beds.getBoundingClientRect().bottom).toBeLessThanOrEqual(
        act.getBoundingClientRect().top + 0.5,
      );
    },
  );
});
