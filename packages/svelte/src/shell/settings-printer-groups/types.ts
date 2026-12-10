import type { PrinterGroups } from '../../data';

/**
 * What the screen reads and asks of the printer groups. The `PrinterGroups`
 * store satisfies it, so this product hands its store straight in.
 */
export type PrinterGroupsSource = Pick<
  PrinterGroups,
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
  | 'setRole'
  | 'writing'
>;

/** A printer a group may hold, as a checkbox names it. */
export interface GroupPrinter {
  id: string;
  name: string;
}

/** A person a group role may be given to, by the subject a grant names. */
export interface GroupPerson {
  /** `user:<id>`. */
  subject: string;
  name: string;
}

export interface SettingsPrinterGroupsScreenProps {
  groups: PrinterGroupsSource;
  /** Every printer the reader may see. */
  printers: readonly GroupPrinter[];
  /** Every person on this server. */
  people: readonly GroupPerson[];
}
