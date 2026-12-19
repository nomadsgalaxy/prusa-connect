// The sample server this screen's stories and tests read: the People screen's
// four people, the access fixtures' printers, a showroom with two of them and
// two people on it, and an empty annex that is the default.
import type {
  DataFault,
  Grant,
  PrinterGroup,
  SignInReview,
  SignInRule,
} from '../../data';
import { GROUP_ROLES, PrinterGroups } from '../../data';
import { fakePrinters } from '../printer-access/access.fixtures';
import type { PrinterGroupsSource, SignInRulesSource } from './types';

export { people, SUBJECT } from '../settings-people/people.fixtures';

export const printers = fakePrinters().items;

export const groups: PrinterGroup[] = [
  {
    id: 'g-showroom',
    name: 'Showroom',
    devices: ['p-core-one', 'p-mk4s'],
    administer: true,
    default: false,
    manage: true,
    new_person_role: 'none',
    new_person_group: '',
  },
  {
    id: 'g-annex',
    name: 'Annex',
    devices: [],
    administer: true,
    default: true,
    manage: true,
    new_person_role: 'none',
    new_person_group: '',
  },
];

/** The annex as the org admin sees it once new people join it as Operator. */
export const annexGivingOperator: PrinterGroup = {
  id: 'g-annex',
  name: 'Annex',
  devices: [],
  administer: true,
  default: true,
  manage: true,
  new_person_role: 'operator',
  new_person_group: '',
};

/** The showroom as a manager of the group, who is not the org admin, sees it. */
export const managed: PrinterGroup[] = [
  {
    id: 'g-showroom',
    name: 'Showroom',
    devices: ['p-core-one', 'p-mk4s'],
    administer: true,
    default: false,
    manage: false,
    new_person_role: 'none',
    new_person_group: '',
  },
];

/** The showroom as somebody who only operates its printers sees it. */
export const readOnly: PrinterGroup[] = [
  {
    id: 'g-showroom',
    name: 'Showroom',
    devices: ['p-core-one'],
    administer: false,
    default: false,
    manage: false,
    new_person_role: 'none',
    new_person_group: '',
  },
];

/**
 * The intern, an organization viewer, operates the showroom. The workshop
 * account is Viewer on it, which its organization role already gives.
 */
export const showroomRoles: Grant[] = [
  {
    object: 'device_group:g-showroom',
    relation: 'operator',
    subject: 'user:intern',
  },
  {
    object: 'device_group:g-showroom',
    relation: 'viewer',
    subject: 'user:workshop',
  },
];

/** A refusal the fault registry has a line for. */
export const denied: DataFault = {
  code: 'core.auth/ACCESS_DENIED',
  traceId: undefined,
  status: 403,
  params: {},
  message: 'the subject does not administer this device group',
};

/**
 * A port the tests can watch. Every write answers straight away and changes
 * nothing, so a test asserts on what was asked for rather than on a store.
 */
export const fakeGroupsSource = (
  items: readonly PrinterGroup[],
  overrides: Partial<PrinterGroupsSource> = {},
): PrinterGroupsSource => ({
  items,
  loading: false,
  loaded: true,
  error: undefined,
  writing: false,
  roleNames: GROUP_ROLES,
  roles: (id) =>
    id === 'g-showroom' && items.some((group) => group.administer)
      ? showroomRoles
      : [],
  add: () => Promise.resolve(),
  create: () => Promise.resolve(),
  rename: () => Promise.resolve(),
  remove: () => Promise.resolve(),
  place: () => Promise.resolve(),
  setRole: () => Promise.resolve(),
  setDefault: () => Promise.resolve(),
  setNewPersonRole: () => Promise.resolve(),
  clearDefault: () => Promise.resolve(),
  ...overrides,
});

/**
 * The real store over a client that answers with these groups and roles, so
 * the pages that merge group roles into their rows read the real merge. Call
 * `load` before drawing.
 */
export const groupsStore = (
  items: readonly PrinterGroup[] = groups,
): PrinterGroups => {
  const done = (): Promise<never> =>
    Promise.reject(new Error('the sample server takes no writes'));

  return new PrinterGroups({
    listDeviceGroups: () => Promise.resolve({ items: [...items] }),
    listGrants: (request) =>
      Promise.resolve({
        items: request.path.object_id === 'g-showroom' ? showroomRoles : [],
      }),
    createDeviceGroup: done,
    renameDeviceGroup: done,
    deleteDeviceGroup: done,
    setDefaultDeviceGroup: done,
    clearDefaultDeviceGroup: done,
    writeGrant: done,
    withdrawGrant: done,
  });
};

/**
 * The farm's sign-in rules: the provider's farm-operators operate the
 * showroom, its it-admins administer the org, and everyone else views the
 * annex. Jana matched the reviewed rule and waits for the admin.
 */
export const signInRules: SignInRule[] = [
  {
    id: 'r-farm',
    idp_group: 'farm-operators',
    device_group: 'g-showroom',
    role: 'operator',
    auto: false,
  },
  {
    id: 'r-admins',
    idp_group: 'it-admins',
    device_group: '',
    role: 'admin',
    auto: true,
  },
  {
    id: 'r-rest',
    idp_group: '',
    device_group: 'g-annex',
    role: 'viewer',
    auto: true,
  },
];

export const signInReviews: SignInReview[] = [
  { principal: 'jana', rule_id: 'r-farm', state: 'pending' },
  { principal: 'intern', rule_id: 'r-farm', state: 'approved' },
];

/** A port for the sign-in rules card, as fakeGroupsSource is for the groups. */
export const fakeRulesSource = (
  items: readonly SignInRule[] = signInRules,
  overrides: Partial<SignInRulesSource> = {},
): SignInRulesSource => ({
  items,
  reviews: signInReviews,
  groupsClaim: 'groups',
  loaded: true,
  error: undefined,
  writing: false,
  create: () => Promise.resolve(),
  setAuto: () => Promise.resolve(),
  remove: () => Promise.resolve(),
  review: () => Promise.resolve(),
  ...overrides,
});
