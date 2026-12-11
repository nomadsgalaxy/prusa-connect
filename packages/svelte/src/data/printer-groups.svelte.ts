// The printer groups on this server, the roles written on each, and the
// writes that change them.
import { type DataFault, faultOf } from './fault';
import type { Grant } from './services/grants';
import {
  GROUP_ROLES,
  type GroupRole,
  isGroupRole,
  type NewPersonRole,
  placePrinter,
  type PrinterGroup,
  type PrinterGroupsClient,
  readGroupRoles,
  setGroupRole,
} from './services/printer-groups';

/** The strongest role printer groups give one person on one printer. */
export interface GroupReach {
  role: GroupRole;
  /** The group it comes from: the first by name among equals. */
  group: PrinterGroup;
}

/** One role one person holds on one group. */
export interface GroupHolding {
  group: PrinterGroup;
  role: GroupRole;
}

const rankOf = (role: GroupRole): number => GROUP_ROLES.indexOf(role);

/** The strongest of the roles one subject holds in a list of grants. */
const strongest = (
  grants: readonly Grant[],
  subject: string,
): GroupRole | undefined =>
  grants
    .filter((grant) => grant.subject === subject)
    .map((grant) => grant.relation)
    .filter(isGroupRole)
    .reduce<GroupRole | undefined>(
      (best, role) =>
        best === undefined || rankOf(role) > rankOf(best) ? role : best,
      undefined,
    );

/**
 * A shared store, so a class (svelte-5.md). It is not optimistic: a change is
 * drawn once the server applied it and the groups were read again, so a
 * refused write leaves the page as the server holds it.
 */
export class PrinterGroups {
  readonly #client: PrinterGroupsClient;

  #items = $state.raw<readonly PrinterGroup[]>([]);
  #roles = $state.raw<Readonly<Record<string, readonly Grant[]>>>({});
  #loading = $state(false);
  #loaded = $state(false);
  #error = $state<DataFault | undefined>(undefined);
  #writing = $state(false);
  #flight: Promise<void> | undefined;
  // Counts the resets. A request that started before a reset records nothing.
  #resets = 0;

  constructor(client: PrinterGroupsClient) {
    this.#client = client;
  }

  /** Read-only by design: the groups are the server's (svelte-5.md). */
  get items(): readonly PrinterGroup[] {
    return this.#items;
  }

  get loading(): boolean {
    return this.#loading;
  }

  /** True once a read has answered, which tells "no groups" from "not read". */
  get loaded(): boolean {
    return this.#loaded;
  }

  /** The last refused read or write. */
  get error(): DataFault | undefined {
    return this.#error;
  }

  /** True while a write is in flight. */
  get writing(): boolean {
    return this.#writing;
  }

  /** The three roles a group grant takes, least power first. */
  readonly roleNames: readonly GroupRole[] = GROUP_ROLES;

  /**
   * The roles written on one group. Empty for a group this person does not
   * administer, whose roles they may not read.
   */
  roles(id: string): readonly Grant[] {
    return this.#roles[id] ?? [];
  }

  /** The groups one printer is in, among those the reader may see. */
  groupsOf(deviceId: string): PrinterGroup[] {
    return this.#items.filter((group) =>
      (group.devices ?? []).includes(deviceId),
    );
  }

  /**
   * The strongest role the groups give one person on one printer, read from
   * the groups whose roles this reader may read. A group they do not
   * administer is left out, and `unread` names those.
   */
  reach(deviceId: string, subject: string): GroupReach | undefined {
    let best: GroupReach | undefined;
    for (const group of this.groupsOf(deviceId)) {
      const role = strongest(this.roles(group.id), subject);
      if (role === undefined) continue;
      if (
        best === undefined ||
        rankOf(role) > rankOf(best.role) ||
        (rankOf(role) === rankOf(best.role) &&
          group.name.localeCompare(best.group.name) < 0)
      ) {
        best = { role, group };
      }
    }

    return best;
  }

  /** The groups one printer is in whose roles this reader may not read. */
  unread(deviceId: string): PrinterGroup[] {
    return this.groupsOf(deviceId).filter((group) => !group.administer);
  }

  /** Every group one person holds a role on, by name. */
  heldBy(subject: string): GroupHolding[] {
    return this.#items
      .flatMap((group) => {
        const role = strongest(this.roles(group.id), subject);

        return role === undefined ? [] : [{ group, role }];
      })
      .sort((a, b) => a.group.name.localeCompare(b.group.name));
  }

  /** A second call while one read is in flight is given that read. */
  load(): Promise<void> {
    if (this.#flight) return this.#flight;

    const flight = this.#read().finally(() => {
      if (this.#flight === flight) this.#flight = undefined;
    });
    this.#flight = flight;

    return flight;
  }

  async create(name: string): Promise<void> {
    if (name.trim() === '') return;

    await this.#write(async () => {
      await this.#client.createDeviceGroup({ body: { name } });
    });
  }

  async rename(id: string, name: string): Promise<void> {
    if (name.trim() === '') return;

    await this.#write(async () => {
      await this.#client.renameDeviceGroup({
        path: { group_id: id },
        body: { name },
      });
    });
  }

  async remove(id: string): Promise<void> {
    await this.#write(async () => {
      await this.#client.deleteDeviceGroup({ path: { group_id: id } });
    });
  }

  /**
   * Makes a group the one new printers join. With `adopt`, every printer in
   * no group joins it now as well.
   */
  async setDefault(id: string, adopt: boolean): Promise<void> {
    await this.#write(async () => {
      await this.#client.setDefaultDeviceGroup({
        path: { group_id: id },
        body: { adopt_ungrouped: adopt },
      });
    });
  }

  /**
   * Sets the role a person signing in for the first time gets on the default
   * group. People who signed in before keep what they hold.
   */
  async setNewPersonRole(id: string, role: NewPersonRole): Promise<void> {
    await this.#write(async () => {
      await this.#client.setDefaultDeviceGroup({
        path: { group_id: id },
        body: { new_person_role: role },
      });
    });
  }

  /** Stops a group being the default, so the org has none. */
  async clearDefault(id: string): Promise<void> {
    await this.#write(async () => {
      await this.#client.clearDefaultDeviceGroup({ path: { group_id: id } });
    });
  }

  /** Puts one printer in the group, or takes it out. */
  async place(id: string, deviceId: string, inside: boolean): Promise<void> {
    await this.#write(() => placePrinter(this.#client, id, deviceId, inside));
  }

  /** Puts several printers in the group, one grant each, in one write. */
  async add(id: string, deviceIds: readonly string[]): Promise<void> {
    if (deviceIds.length === 0) return;

    await this.#write(async () => {
      for (const deviceId of deviceIds) {
        await placePrinter(this.#client, id, deviceId, true);
      }
    });
  }

  /** Gives one person a role on the group, or with none takes theirs away. */
  async setRole(
    id: string,
    subject: string,
    role: GroupRole | undefined,
  ): Promise<void> {
    const held = this.roles(id)
      .filter((grant) => grant.subject === subject)
      .map((grant) => grant.relation)
      .filter(isGroupRole);

    await this.#write(() =>
      setGroupRole(this.#client, id, subject, role, held),
    );
  }

  /**
   * Forgets what this store read. The app calls it when the person signed in
   * changes, so the next person never sees what the last one could.
   */
  reset(): void {
    this.#resets += 1;
    this.#flight = undefined;
    this.#items = [];
    this.#roles = {};
    this.#loading = false;
    this.#loaded = false;
    this.#error = undefined;
    this.#writing = false;
  }

  /** A write, then the groups read again whether or not it landed. */
  async #write(run: () => Promise<void>): Promise<void> {
    if (this.#writing) return;

    const resets = this.#resets;
    this.#writing = true;
    this.#error = undefined;
    let refused: DataFault | undefined;
    try {
      await run();
    } catch (thrown) {
      refused = faultOf(thrown);
    }
    if (resets !== this.#resets) return;
    // A sequence refused halfway has still changed what the server holds.
    await this.#read();
    if (resets !== this.#resets) return;
    if (refused !== undefined) this.#error = refused;
    this.#writing = false;
  }

  async #read(): Promise<void> {
    const resets = this.#resets;
    this.#loading = true;
    try {
      const page = await this.#client.listDeviceGroups();
      const items = page.items ?? [];
      // Only an administrator of a group may read its roles, so the others
      // are not asked for.
      const read = await Promise.all(
        items.map((group) =>
          group.administer
            ? readGroupRoles(this.#client, group.id)
            : Promise.resolve([]),
        ),
      );
      if (resets !== this.#resets) return;
      this.#items = items;
      this.#roles = Object.fromEntries(
        items.map((group, index) => [group.id, read[index] ?? []]),
      );
      this.#loaded = true;
      this.#error = undefined;
    } catch (thrown) {
      if (resets === this.#resets) this.#error = faultOf(thrown);
    } finally {
      if (resets === this.#resets) this.#loading = false;
    }
  }
}
