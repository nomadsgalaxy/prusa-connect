import { describe, expect, it } from 'vitest';
import { render } from 'vitest-browser-svelte';

import BulkBarProbe from '../../test/bulk-bar-probe.svelte';

// A finger gets buttons of at least 44px each way, which changes where the
// rows of a wrapped bar break and how tall the bar is.
describe('BulkBar under a finger', () => {
  it('keeps every control inside a wrapped bar in a stretched column', async () => {
    const { container } = await render(BulkBarProbe, {
      props: {
        width: 340,
        stretched: true,
        label: '4 selected',
        selectAllLabel: 'Select all 40',
        clearLabel: 'Clear selection',
        download: 'Download 3 files',
        move: 'Move to…',
        remove: 'Delete',
      },
    });
    const bar = container.querySelector(
      '[data-part="space"] .flex-col',
    )?.firstElementChild;
    if (!(bar instanceof HTMLElement)) throw new Error('no bar rendered');
    const box = bar.getBoundingClientRect();
    const buttons = [...bar.querySelectorAll('button')];

    expect(buttons.length).toBeGreaterThan(3);
    for (const item of bar.children) {
      const rect = item.getBoundingClientRect();
      const name = item.textContent.trim() || item.tagName;
      expect(rect.bottom, `${name} ends inside the bar`).toBeLessThanOrEqual(
        box.bottom + 0.5,
      );
      expect(rect.right, `${name} stays inside the bar`).toBeLessThanOrEqual(
        box.right + 0.5,
      );
    }
    for (const button of buttons) {
      expect(button.getBoundingClientRect().height).toBeGreaterThanOrEqual(44);
    }
    expect(bar.scrollWidth).toBeLessThanOrEqual(bar.clientWidth + 1);
  });
});
