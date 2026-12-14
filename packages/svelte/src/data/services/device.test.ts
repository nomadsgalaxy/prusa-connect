import { describe, expect, it } from 'vitest';

import { folderOf, namesFile } from './device';

describe('folderOf', () => {
  it.each([
    ['usb/models/part.bgcode', 'usb/models'],
    ['/usb/part.bgcode', 'usb'],
    ['part.bgcode', ''],
    // A path that ends in a slash names a folder, which its parent holds.
    ['/usb/models/', 'usb'],
    ['usb/', ''],
  ])('%s is in %j', (path, folder) => {
    expect(folderOf(path)).toBe(folder);
  });
});

describe('namesFile', () => {
  const bracket = {
    display_name: 'Bracket.bgcode',
    name: 'BRACK~1.BGC',
    path: 'usb/Bracket.bgcode',
  };

  // The storage is FAT: one name in two spellings is one entry.
  it.each([
    ['the long name in another case', 'bracket.BGCODE', true],
    ['the short name', 'brack~1.bgc', true],
    ['another name', 'cube.bgcode', false],
  ])('matches %s', (_, name, found) => {
    expect(namesFile(bracket, name)).toBe(found);
  });

  it('matches the last part of the path of an entry with one name', () => {
    expect(
      namesFile(
        { name: 'part.bgcode', path: 'usb/part.bgcode' },
        'PART.bgcode',
      ),
    ).toBe(true);
  });
});
