import { createRawSnippet } from 'svelte';
import { describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-svelte';

import { expectNoViolations } from '../../test/axe';
import BulkBarProbe from '../../test/bulk-bar-probe.svelte';
import BulkBar from './bulk-bar.svelte';

const snippet = (html: string) =>
  createRawSnippet(() => ({ render: () => html }));

const props = {
  clearLabel: 'Clear selection',
  onClear: () => undefined,
  actions: snippet('<button type="button">Delete</button>'),
  idle: snippet('<button type="button">New folder</button>'),
};

describe('BulkBar', () => {
  // The two states are different jobs, so the row shows one or the other.
  it('swaps the controls of the listing for those of the selection', async () => {
    const { container, rerender } = await render(BulkBar, {
      props: { ...props, count: 0, label: '' },
    });

    expect(container.textContent).toContain('New folder');
    expect(container.textContent).not.toContain('Delete');

    await rerender({ ...props, count: 3, label: '3 selected' });

    expect(container.textContent).toContain('3 selected');
    expect(container.textContent).toContain('Delete');
    expect(container.textContent).not.toContain('New folder');
  });

  // A row that grows as the first box is ticked pushes the listing down under
  // the pointer that ticked it.
  it('keeps one height across the swap', async () => {
    const { container, rerender } = await render(BulkBar, {
      props: { ...props, count: 0, label: '' },
    });

    const row = container.firstElementChild;
    if (row === null) throw new Error('no row rendered');
    const idle = row.getBoundingClientRect().height;

    await rerender({ ...props, count: 3, label: '3 selected' });

    expect(row.getBoundingClientRect().height).toBeCloseTo(idle, 1);
  });

  it('clears the selection on request', async () => {
    const onClear = vi.fn();
    const { getByText } = await render(BulkBar, {
      props: { ...props, count: 3, label: '3 selected', onClear },
    });

    await getByText('Clear selection').click();
    expect(onClear).toHaveBeenCalledTimes(1);
  });

  // Rows on other pages cannot be ticked one by one, so the bar offers them.
  it('offers every row only when asked to', async () => {
    const onSelectAll = vi.fn();
    const { getByText, container, rerender } = await render(BulkBar, {
      props: { ...props, count: 3, label: '3 selected' },
    });
    expect(container.textContent).not.toContain('Select all 40');

    await rerender({
      ...props,
      count: 3,
      label: '3 selected',
      selectAllLabel: 'Select all 40',
      onSelectAll,
    });
    await getByText('Select all 40').click();
    expect(onSelectAll).toHaveBeenCalledTimes(1);
  });

  // A narrow pane, such as a phone, has no room for every action on one row.
  // A row that scrolls sideways leaves its last controls, on a phone Delete
  // among them, past the edge with nothing to say they are there, so the row
  // wraps.
  describe('in a narrow space', () => {
    const words = {
      label: '4 selected',
      selectAllLabel: 'Select all 40',
      clearLabel: 'Clear selection',
      download: 'Download 3 files',
      move: 'Move to…',
      remove: 'Delete',
    };
    // Below what the three actions and the two links need on one row.
    const NARROW = [340, 290];

    it.each(NARROW)(
      'keeps every action inside the bar at %ipx',
      async (width) => {
        const { container, getByRole } = await render(BulkBarProbe, {
          props: { width, ...words },
        });
        const bar = container.querySelector(
          '[data-part="space"]',
        )?.firstElementChild;
        if (!(bar instanceof HTMLElement)) throw new Error('no bar rendered');
        const box = bar.getBoundingClientRect();

        for (const name of [
          words.download,
          words.move,
          words.remove,
          words.selectAllLabel,
          words.clearLabel,
        ]) {
          const rect = getByRole('button', { name })
            .element()
            .getBoundingClientRect();
          expect(
            rect.left,
            `${name} starts inside the bar`,
          ).toBeGreaterThanOrEqual(box.left - 0.5);
          expect(rect.right, `${name} ends inside the bar`).toBeLessThanOrEqual(
            box.right + 0.5,
          );
        }
        // Nothing is left to scroll to.
        expect(bar.scrollWidth).toBeLessThanOrEqual(bar.clientWidth + 1);
        // The row wrapped to get there: Delete is under Download.
        expect(
          getByRole('button', { name: words.remove })
            .element()
            .getBoundingClientRect().top,
        ).toBeGreaterThan(
          getByRole('button', { name: words.download })
            .element()
            .getBoundingClientRect().top,
        );
      },
    );
  });

  // The Storage page seats the bar in a column that a taller neighbour
  // stretches. There a vertical divider that asks for the full height of its
  // row got the height of the whole bar, so a wrapped bar drew its second row
  // below its own border.
  it.each([340, 450])(
    'keeps every row inside the bar in a stretched column at %ipx',
    async (width) => {
      const { container } = await render(BulkBarProbe, {
        props: {
          width,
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

      for (const item of bar.children) {
        const rect = item.getBoundingClientRect();
        expect(
          rect.bottom,
          `${item.textContent.trim() || item.tagName} ends inside the bar`,
        ).toBeLessThanOrEqual(box.bottom + 0.5);
      }
    },
  );

  // The wrap is for a pane that needs it: with room the row stays one row.
  it('keeps every action on one row when there is room', async () => {
    const { getByRole } = await render(BulkBarProbe, {
      props: {
        width: 900,
        label: '4 selected',
        selectAllLabel: 'Select all 40',
        clearLabel: 'Clear selection',
        download: 'Download 3 files',
        move: 'Move to…',
        remove: 'Delete',
      },
    });
    const top = (name: string): number =>
      getByRole('button', { name }).element().getBoundingClientRect().top;

    expect(top('Delete')).toBeCloseTo(top('Download 3 files'), 0);
    expect(top('Clear selection')).toBeCloseTo(top('Download 3 files'), 0);
  });

  it('has nothing axe objects to', async () => {
    const { container } = await render(BulkBar, {
      props: { ...props, count: 3, label: '3 selected' },
    });

    await expectNoViolations(container);
  });
});
