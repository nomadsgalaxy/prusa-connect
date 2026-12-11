import type { Snippet } from 'svelte';

import type {
  AccessGrants,
  Account,
  FleetListing,
  PrinterGroups,
} from '../../data';
import type {
  AccessChoice,
  AccessState,
  DeviceRole,
  OrgRole,
} from '../../domain';
import type { ListingStore, PagerProps } from '../../primitives';

/** One person on one printer, as a row draws it. */
export interface AccessRow {
  key: string;
  deviceId: string;
  subject: string;
  /** The name a row leads with: a username, or a printer's name. */
  primary: string;
  /** A username is drawn in the mono face, as People draws it. */
  mono: boolean;
  /** The facts under the name, already in words. */
  details: readonly string[];
  /** What the row's controls are labelled with: the person, or the printer. */
  name: string;
  orgRole: OrgRole;
  /** The strongest role a printer group gives this person here, if any. */
  group: { role: DeviceRole; name: string } | undefined;
  state: AccessState;
  busy: boolean;
}

/** What a list of rows reads and asks of the grants store. */
export type AccessGrantsSource = Pick<
  AccessGrants,
  | 'busy'
  | 'claimOwnership'
  | 'direct'
  | 'error'
  | 'grants'
  | 'load'
  | 'loaded'
  | 'loading'
  | 'setChoice'
  | 'setNodeControl'
  | 'setOn'
>;

/** What the printer page's card reads of the people on this server. */
export interface AccessPeopleSource {
  readonly items: readonly Account[];
  readonly loaded: boolean;
  readonly loading: boolean;
  readonly error: unknown;
  load(): Promise<void>;
}

export interface AccessRowProps {
  row: AccessRow;
  onOn: (row: AccessRow, on: boolean) => void;
  onChoice: (row: AccessRow, choice: AccessChoice) => void;
}

export interface AccessListProps {
  /** Uses the settings panel frame on a person's access page. */
  settingsPanel?: boolean | undefined;
  title: string;
  description: string;
  rows: readonly AccessRow[];
  /** True until the first read of every list the rows need has answered. */
  waiting: boolean;
  /** A refused read or write, drawn above the rows. */
  fault: unknown;
  search: string;
  onSearch: (next: string) => void;
  searchLabel: string;
  /** What the empty list says, with and without a search. */
  empty: { heading: string; note?: string | undefined };
  pager?: PagerProps | undefined;
  onOn: AccessRowProps['onOn'];
  onChoice: AccessRowProps['onChoice'];
  /** Drawn instead of the rows, for a list that has nothing to change. */
  instead?: Snippet | undefined;
  /** Drawn above the fault and the rows. */
  notice?: Snippet | undefined;
  /** A button beside the title, such as one that adds a row. */
  action?: Snippet | undefined;
}

/**
 * What an access list reads of the printer groups, to say which rows a group
 * gives a role to. The `PrinterGroups` store satisfies it.
 */
export type AccessGroupsSource = Pick<
  PrinterGroups,
  'heldBy' | 'load' | 'loaded' | 'reach' | 'unread'
>;

export interface PrinterAccessCardProps {
  deviceId: string;
  /** What the caller may do on this printer, from the printer's record. */
  callerActions: readonly string[] | undefined;
  people: AccessPeopleSource;
  grants: AccessGrantsSource;
  /** The signed-in subject, whose own row is locked. */
  self: string | undefined;
  /** Where the page size is kept. A test hands in a map. */
  store?: ListingStore;
  /** Called once the caller has become the printer's owner. */
  onOwned?: (() => void) | undefined;
  /**
   * The Node ID of the server directly above this one, which the card offers
   * to let control this printer. Absent while no link joins a server above,
   * and for a printer of a server below.
   */
  parent?: string | undefined;
  /** The printer groups, to show a role a group gives. Absent shows none. */
  groups?: AccessGroupsSource | undefined;
}

/** What the person page reads of the server's page of the fleet. */
export type AccessPrintersSource = Pick<
  FleetListing,
  'items' | 'loaded' | 'query' | 'setQuery' | 'total'
>;

export interface PersonAccessScreenProps {
  /** The person, absent until the accounts were read or when there is none. */
  account: Account | undefined;
  /** Tells "no such person" from "not read yet". */
  accountsLoaded: boolean;
  printers: AccessPrintersSource;
  grants: AccessGrantsSource;
  self: string | undefined;
  peopleHref: string;
  /** The printer groups, to show a role a group gives. Absent shows none. */
  groups?: AccessGroupsSource | undefined;
  /** Where one group's page is. */
  groupHref?: ((id: string) => string) | undefined;
}
