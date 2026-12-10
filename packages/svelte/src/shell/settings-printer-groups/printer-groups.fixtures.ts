// The sample server this screen's stories and tests read: a showroom with two
// printers and two people on it, an empty annex, three printers and three
// people.
import type { DataFault, Grant, PrinterGroup } from '../../data';
import { GROUP_ROLES } from '../../data';
import type { GroupPerson, GroupPrinter, PrinterGroupsSource } from './types';

export const printers: GroupPrinter[] = [
  { id: 'p-mk4', name: 'MK4 by the window' },
  { id: 'p-xl', name: 'XL five-tool' },
  { id: 'p-mini', name: 'MINI in the workshop' },
];

export const people: GroupPerson[] = [
  { subject: 'user:jana', name: 'Jana Dvořáková' },
  { subject: 'user:workshop', name: 'Workshop shared account' },
  { subject: 'user:intern', name: 'intern@printfarm.example' },
];

export const groups: PrinterGroup[] = [
  {
    id: 'g-showroom',
    name: 'Showroom',
    devices: ['p-mk4', 'p-xl'],
    administer: true,
    default: false,
    manage: true,
  },
  {
    id: 'g-annex',
    name: 'Annex',
    devices: [],
    administer: true,
    default: true,
    manage: true,
  },
];

/** The showroom as a manager of the group, who is not the org admin, sees it. */
export const managed: PrinterGroup[] = [
  {
    id: 'g-showroom',
    name: 'Showroom',
    devices: ['p-mk4', 'p-xl'],
    administer: true,
    default: false,
    manage: false,
  },
];

/** The showroom as somebody who only operates its printers sees it. */
export const readOnly: PrinterGroup[] = [
  {
    id: 'g-showroom',
    name: 'Showroom',
    devices: ['p-mk4'],
    administer: false,
    default: false,
    manage: false,
  },
];

const showroomRoles: Grant[] = [
  {
    object: 'device_group:g-showroom',
    relation: 'operator',
    subject: 'user:jana',
  },
  {
    object: 'device_group:g-showroom',
    relation: 'viewer',
    subject: 'user:intern',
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
  roles: (id) => (id === 'g-showroom' ? showroomRoles : []),
  create: () => Promise.resolve(),
  rename: () => Promise.resolve(),
  remove: () => Promise.resolve(),
  place: () => Promise.resolve(),
  setRole: () => Promise.resolve(),
  setDefault: () => Promise.resolve(),
  clearDefault: () => Promise.resolve(),
  ...overrides,
});
