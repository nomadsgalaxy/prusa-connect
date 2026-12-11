import type { Account, PrinterGroup, PrinterGroups } from '../../data';
import type { Device } from '../../domain';
import type { ListingStore } from '../../primitives';

/**
 * What the screens read and ask of the printer groups. The `PrinterGroups`
 * store satisfies it, so this product hands its store straight in.
 */
export type PrinterGroupsSource = Pick<
  PrinterGroups,
  | 'add'
  | 'clearDefault'
  | 'create'
  | 'error'
  | 'items'
  | 'loaded'
  | 'loading'
  | 'place'
  | 'remove'
  | 'rename'
  | 'roleNames'
  | 'roles'
  | 'setDefault'
  | 'setNewPersonRole'
  | 'setRole'
  | 'writing'
>;

/** A column of the groups listing. A reader puts any but the name away. */
export type GroupFieldId = 'name' | 'printers' | 'people' | 'actions';

/** One group as the listing draws it. */
export interface GroupRow {
  id: string;
  name: string;
  isDefault: boolean;
  /** The printers in it that the reader may see. */
  printers: number;
  /** The people holding a role on it, or undefined when the reader may not read them. */
  people: number | undefined;
  group: PrinterGroup;
}

export interface SettingsPrinterGroupsScreenProps {
  groups: PrinterGroupsSource;
  /** Every person on this server, to count who a delete takes a role from. */
  people: readonly Account[];
  /** Where one group's page is. */
  groupHref: (id: string) => string;
  store?: ListingStore;
}

export interface PrinterGroupScreenProps {
  /** The group, absent until the groups were read or when there is none. */
  group: PrinterGroup | undefined;
  groups: PrinterGroupsSource;
  /** Every printer the reader may see. */
  printers: readonly Device[];
  /** Every person on this server. */
  people: readonly Account[];
  /** The signed-in subject, whose own row is locked. */
  self: string | undefined;
  /** The groups listing, the trail's parent. */
  groupsHref: string;
  /** Where one printer's page is. */
  printerHref?: ((id: string) => string) | undefined;
  store?: ListingStore;
}
