// The requests behind printer groups: the groups themselves, the roles written
// on each, and the grant that puts a printer in one.
import type { PrusaConnect } from '@prusa/connect';

import type { Grant } from './grants';

/** One printer group, as `list-device-groups` answers it. */
export type PrinterGroup = NonNullable<
  Awaited<ReturnType<PrusaConnect['listDeviceGroups']>>['items']
>[number];

/** The roles a group grant takes, least power first. */
export const GROUP_ROLES = ['viewer', 'operator', 'manager'] as const;

export type GroupRole = (typeof GROUP_ROLES)[number];

/** The role a person signing in for the first time gets on the default group. */
export type NewPersonRole = PrinterGroup['new_person_role'];

/** What the printer groups store needs of the SDK. */
export type PrinterGroupsClient = Pick<
  PrusaConnect,
  | 'listDeviceGroups'
  | 'createDeviceGroup'
  | 'renameDeviceGroup'
  | 'deleteDeviceGroup'
  | 'setDefaultDeviceGroup'
  | 'clearDefaultDeviceGroup'
  | 'listGrants'
  | 'writeGrant'
  | 'withdrawGrant'
>;

export const isGroupRole = (relation: string): relation is GroupRole =>
  (GROUP_ROLES as readonly string[]).includes(relation);

/** The roles written on one group. Its org edge is structure, and left out. */
export const readGroupRoles = async (
  client: PrinterGroupsClient,
  id: string,
): Promise<readonly Grant[]> =>
  (
    (
      await client.listGrants({
        path: { object_type: 'device_group', object_id: id },
      })
    ).items ?? []
  ).filter((grant) => isGroupRole(grant.relation));

const groupPath = (id: string) => ({
  object_type: 'device_group' as const,
  object_id: id,
});

/** Gives one subject one role on a group and takes any other they held there. */
export const setGroupRole = async (
  client: PrinterGroupsClient,
  id: string,
  subject: string,
  role: GroupRole | undefined,
  held: readonly GroupRole[],
): Promise<void> => {
  // The new role first, so a refused write takes nothing away.
  if (role !== undefined && !held.includes(role)) {
    await client.writeGrant({
      path: groupPath(id),
      body: { relation: role, subject },
    });
  }
  for (const old of held) {
    if (old === role) continue;
    await client.withdrawGrant({
      path: groupPath(id),
      query: { relation: old, subject },
    });
  }
};

/** Puts one printer in a group, or takes it out. */
export const placePrinter = async (
  client: PrinterGroupsClient,
  id: string,
  deviceId: string,
  inside: boolean,
): Promise<void> => {
  const path = { object_type: 'device' as const, object_id: deviceId };
  const grant = { relation: 'group', subject: `device_group:${id}` };
  if (inside) await client.writeGrant({ path, body: grant });
  else await client.withdrawGrant({ path, query: grant });
};
