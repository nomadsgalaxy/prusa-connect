// The groups as the listing draws them, the rows of one group's people, and
// the count a delete warns about.
import type {
  Account,
  Grant,
  GroupRole,
  PrinterGroup,
  SignInRole,
  SignInRule,
} from '../../data';
import {
  ACCESS_LEVEL,
  type AccessChoice,
  type AccessState,
  orgRoleOf,
} from '../../domain';
import { t } from '../../i18n';
import { displayNameOf, orgRoleLabel } from '../printer-access/presentation';
import type { AccessRow } from '../printer-access/types';
import type { GroupRow, PrinterGroupsSource } from './types';

/** The key per group role. The same names the printer Access list uses. */
export const GROUP_ROLE_KEY: Record<GroupRole, string> = {
  viewer: 'printerAccess.choice.viewer',
  operator: 'printerAccess.choice.operator',
  manager: 'printerAccess.choice.manager',
};

/** The key per role a sign-in rule gives. Admin is People's organization role. */
export const SIGN_IN_ROLE_KEY: Record<SignInRole, string> = {
  ...GROUP_ROLE_KEY,
  admin: 'settingsPeople.role.admin',
};

/**
 * What a rule gives, in words: a role on a group, or admin of the org. A
 * group the reader cannot see any more is named by its id.
 */
export const ruleGivesOf = (
  rule: SignInRule,
  groups: readonly PrinterGroup[],
): string => {
  if (rule.role === 'admin') return t('signInRules.gives.admin');
  const group =
    groups.find((item) => item.id === rule.device_group)?.name ??
    rule.device_group;

  return t('signInRules.gives', {
    role: t(SIGN_IN_ROLE_KEY[rule.role]),
    group,
  });
};

/** A person a review names, by name where this server knows them. */
export const reviewedNameOf = (
  principal: string,
  people: readonly Account[],
): string => {
  const person = people.find((item) => item.subject === `user:${principal}`);

  return person === undefined ? principal : displayNameOf(person);
};

const isGroupRole = (relation: string): relation is GroupRole =>
  relation === 'viewer' || relation === 'operator' || relation === 'manager';

/** Every group as a row. People are counted only where the roles were read. */
export const groupRowsOf = (groups: PrinterGroupsSource): GroupRow[] =>
  groups.items.map((group) => ({
    id: group.id,
    name: group.name,
    isDefault: group.default,
    printers: group.devices?.length ?? 0,
    people: group.administer
      ? new Set(groups.roles(group.id).map((grant) => grant.subject)).size
      : undefined,
    group,
  }));

/** The role each subject holds on a group, the strongest when several. */
export const rolesBySubject = (
  grants: readonly Grant[],
): Map<string, GroupRole> => {
  const out = new Map<string, GroupRole>();
  for (const grant of grants) {
    if (!isGroupRole(grant.relation)) continue;
    const held = out.get(grant.subject);
    if (
      held === undefined ||
      ACCESS_LEVEL[grant.relation] > ACCESS_LEVEL[held]
    ) {
      out.set(grant.subject, grant.relation);
    }
  }

  return out;
};

/**
 * How many people the delete takes something from: those whose role on the
 * group is above their organization role. An organization operator who is
 * Viewer on the group loses nothing.
 */
export const losingCount = (
  grants: readonly Grant[],
  people: readonly Account[],
): number => {
  const orgRole = new Map(
    people.map((person) => [person.subject, orgRoleOf(person.role)]),
  );
  let count = 0;
  for (const [subject, role] of rolesBySubject(grants)) {
    const org = orgRole.get(subject) ?? '';
    if (ACCESS_LEVEL[role] > ACCESS_LEVEL[org]) count += 1;
  }

  return count;
};

/**
 * The row state of one person on one group. The select offers the three group
 * roles; one the organization role already gives is offered but blocked, and
 * the switch takes the role away.
 */
const groupStateOf = (
  orgLevel: number,
  role: GroupRole,
  isSelf: boolean,
): AccessState =>
  isSelf
    ? { kind: 'locked', lock: 'self' }
    : {
        kind: 'editable',
        on: true,
        choice: role,
        inert: ACCESS_LEVEL[role] <= orgLevel,
        throughGroup: false,
        inertByGroup: false,
        options: (['viewer', 'operator', 'manager'] as const).map(
          (value: AccessChoice) => ({
            value,
            blocked:
              value !== 'org' && ACCESS_LEVEL[value] <= orgLevel
                ? 'inOrg'
                : undefined,
          }),
        ),
        switchBlocked: undefined,
      };

/** Everyone holding a role on one group, as the access rows draw them. */
export const groupPeopleRowsOf = (
  group: PrinterGroup,
  grants: readonly Grant[],
  people: readonly Account[],
  self: string | undefined,
  busy: boolean,
): AccessRow[] => {
  const held = rolesBySubject(grants);

  return people.flatMap((account) => {
    const role = held.get(account.subject);
    if (role === undefined) return [];
    const orgRole = orgRoleOf(account.role);
    const name = displayNameOf(account);

    return [
      {
        key: `${group.id}\u0000${account.subject}`,
        deviceId: group.id,
        subject: account.subject,
        primary: account.username,
        mono: true,
        details: [
          ...(name === account.username ? [] : [name]),
          orgRoleLabel(account.role),
        ],
        name,
        orgRole,
        group: undefined,
        state: groupStateOf(
          ACCESS_LEVEL[orgRole],
          role,
          account.subject === self,
        ),
        busy,
      },
    ];
  });
};
