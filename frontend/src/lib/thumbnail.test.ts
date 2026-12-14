import { describe, expect, it } from 'vitest';

import { printerThumbnails, printerThumbnailUrl } from './thumbnail';

const client = { url: 'http://connect.local' };

const queryOf = (address: string): URLSearchParams =>
  new URL(address).searchParams;

describe('printerThumbnailUrl', () => {
  // The size names the file with its path, so the core serves no picture of
  // a file of another size at that path.
  it('names the size a print recorded', () => {
    const query = queryOf(
      printerThumbnailUrl(client, 'mk4', 'usb/bracket.bgcode', 482_113),
    );

    expect(query.get('path')).toBe('usb/bracket.bgcode');
    expect(query.get('size')).toBe('482113');
    expect(query.has('modified')).toBe(false);
  });

  it('names no size for a print that recorded none', () => {
    const query = queryOf(
      printerThumbnailUrl(client, 'mk4', 'usb/bracket.bgcode'),
    );

    expect(query.has('size')).toBe(false);
  });

  // The app hands every screen this one, so the size a screen passes reaches
  // the address.
  it('passes the size through the one the app hands the screens', () => {
    const query = queryOf(
      printerThumbnails(client)('mk4', 'usb/bracket.bgcode', 482_113),
    );

    expect(query.get('size')).toBe('482113');
  });
});
