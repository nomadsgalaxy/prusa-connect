import { describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import FavouriteStar from './favourite-star.svelte';

const drawn = async (on: boolean) => {
  const onpress = vi.fn();
  await render(FavouriteStar, {
    on,
    label: 'Star PLA',
    disabled: false,
    onpress,
  });
  const button = page.getByRole('button', { name: 'Star PLA' });
  const star = page.getByTestId('star').element();

  return { onpress, button, star };
};

// The test stylesheet has no rule for a toggle's pressed fill, so a computed
// background alone would pass a filled button too. The variant and the
// missing pressed state say what the person sees.
const unfilled = async (button: ReturnType<typeof page.getByRole>) => {
  await expect.element(button).toHaveAttribute('data-variant', 'ghost');
  await expect.element(button).toHaveAttribute('data-slot', 'button');
  await expect.element(button).not.toHaveAttribute('data-state', 'on');
};

describe('the favourite star', () => {
  it('draws an outline star on a button with no fill', async () => {
    const { button, star } = await drawn(false);

    await expect.element(button).toHaveAttribute('aria-pressed', 'false');
    expect(getComputedStyle(star).fill).toBe('none');
    await unfilled(button);
    expect(getComputedStyle(button.element()).backgroundColor).toBe(
      'rgba(0, 0, 0, 0)',
    );
  });

  it('draws a solid star for a favourite, still with no button fill', async () => {
    const { button, star } = await drawn(true);

    await expect.element(button).toHaveAttribute('aria-pressed', 'true');
    expect(getComputedStyle(star).fill).not.toBe('none');
    await unfilled(button);
    expect(getComputedStyle(button.element()).backgroundColor).toBe(
      'rgba(0, 0, 0, 0)',
    );
  });

  it('asks for the other state when pressed', async () => {
    const { button, onpress } = await drawn(true);

    await button.click();

    expect(onpress).toHaveBeenCalledWith(false);
  });
});
