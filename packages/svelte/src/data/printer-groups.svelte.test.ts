import { describe, expect, it } from 'vitest';

import { PrinterGroups } from './printer-groups.svelte';
import type { Grant } from './services/grants';
import type {
  PrinterGroup,
  PrinterGroupsClient,
} from './services/printer-groups';
import { StubApiError } from './stubs';

/**
 * A server holding groups and grants, which records every write and answers
 * the reads from what it holds. `refuseRoles` stands in for a group the
 * person may see a printer in and does not administer.
 */
const stubServer = (
  options: { refuseRoles?: string[]; refuseWrites?: boolean } = {},
) => {
  const groups: PrinterGroup[] = [];
  const grants: Grant[] = [];
  const writes: string[] = [];

  const client: PrinterGroupsClient = {
    listDeviceGroups: () =>
      Promise.resolve({
        items: groups.map((group) => ({
          ...group,
          administer: !options.refuseRoles?.includes(group.id),
          devices: grants
            .filter(
              (grant) =>
                grant.relation === 'group' &&
                grant.subject === `device_group:${group.id}`,
            )
            .map((grant) => grant.object.replace('device:', '')),
        })),
      }),
    createDeviceGroup: (request) => {
      const made = {
        id: `g-${String(groups.length + 1)}`,
        name: request.body.name,
        devices: [],
        administer: true,
        default: false,
        manage: true,
        new_person_role: 'none' as const,
        new_person_group: '',
      };
      groups.push(made);
      grants.push({
        object: `device_group:${made.id}`,
        relation: 'org',
        subject: 'org:local',
      });
      writes.push(`create ${made.name}`);

      return Promise.resolve(made);
    },
    renameDeviceGroup: (request) => {
      const group = groups.find((one) => one.id === request.path.group_id);
      if (group !== undefined) group.name = request.body.name;
      writes.push(`rename ${request.path.group_id} ${request.body.name}`);

      return Promise.resolve();
    },
    setDefaultDeviceGroup: (request) => {
      writes.push(
        `default ${request.path.group_id} ${String(request.body?.adopt_ungrouped)}` +
          (request.body?.new_person_role === undefined
            ? ''
            : ` new people ${request.body.new_person_role}`),
      );

      return Promise.resolve();
    },
    clearDefaultDeviceGroup: (request) => {
      writes.push(`clear ${request.path.group_id}`);

      return Promise.resolve();
    },
    deleteDeviceGroup: (request) => {
      const at = groups.findIndex((one) => one.id === request.path.group_id);
      groups.splice(at, 1);
      writes.push(`delete ${request.path.group_id}`);

      return Promise.resolve();
    },
    listGrants: (request) => {
      const object = `${request.path.object_type}:${request.path.object_id}`;
      if (options.refuseRoles?.includes(request.path.object_id)) {
        return Promise.reject(new StubApiError('ACCESS_DENIED'));
      }

      return Promise.resolve({
        items: grants.filter((grant) => grant.object === object),
      });
    },
    writeGrant: (request) => {
      if (options.refuseWrites) {
        return Promise.reject(new StubApiError('ACCESS_DENIED'));
      }
      const grant = {
        object: `${request.path.object_type}:${request.path.object_id}`,
        relation: request.body.relation,
        subject: request.body.subject,
      };
      grants.push(grant);
      writes.push(`write ${grant.object}#${grant.relation}@${grant.subject}`);

      return Promise.resolve(grant);
    },
    withdrawGrant: (request) => {
      const object = `${request.path.object_type}:${request.path.object_id}`;
      const at = grants.findIndex(
        (grant) =>
          grant.object === object &&
          grant.relation === request.query.relation &&
          grant.subject === request.query.subject,
      );
      if (at >= 0) grants.splice(at, 1);
      writes.push(
        `withdraw ${object}#${request.query.relation}@${request.query.subject}`,
      );

      return Promise.resolve();
    },
  };

  return { client, writes };
};

describe('PrinterGroups', () => {
  it('creates a group and reads it back with no printers and no roles', async () => {
    const { client } = stubServer();
    const groups = new PrinterGroups(client);

    await groups.create('Showroom');

    expect(groups.loaded).toBe(true);
    expect(groups.items).toEqual([
      {
        id: 'g-1',
        name: 'Showroom',
        devices: [],
        administer: true,
        default: false,
        manage: true,
        new_person_role: 'none',
        new_person_group: '',
      },
    ]);
    expect(groups.roles('g-1')).toEqual([]);
  });

  it('puts a printer in a group and takes it out through the printer grant', async () => {
    const { client, writes } = stubServer();
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');

    await groups.place('g-1', 'p1', true);
    expect(groups.items[0]?.devices).toEqual(['p1']);

    await groups.place('g-1', 'p1', false);
    expect(groups.items[0]?.devices).toEqual([]);
    expect(writes.slice(1)).toEqual([
      'write device:p1#group@device_group:g-1',
      'withdraw device:p1#group@device_group:g-1',
    ]);
  });

  it('moves a person to another role by writing the new one before taking the old', async () => {
    const { client, writes } = stubServer();
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');

    await groups.setRole('g-1', 'user:alice', 'viewer');
    await groups.setRole('g-1', 'user:alice', 'operator');

    expect(groups.roles('g-1')).toEqual([
      {
        object: 'device_group:g-1',
        relation: 'operator',
        subject: 'user:alice',
      },
    ]);
    expect(writes.slice(2)).toEqual([
      'write device_group:g-1#operator@user:alice',
      'withdraw device_group:g-1#viewer@user:alice',
    ]);

    await groups.setRole('g-1', 'user:alice', undefined);
    expect(groups.roles('g-1')).toEqual([]);
  });

  it('adds several printers in one write and reads the group once after', async () => {
    const { client, writes } = stubServer();
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');

    await groups.add('g-1', ['p1', 'p2']);

    expect(groups.items[0]?.devices).toEqual(['p1', 'p2']);
    expect(writes.slice(1)).toEqual([
      'write device:p1#group@device_group:g-1',
      'write device:p2#group@device_group:g-1',
    ]);
  });

  it('answers the strongest role the groups give one person on one printer', async () => {
    const { client } = stubServer();
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');
    await groups.create('Annex');
    await groups.add('g-1', ['p1']);
    await groups.add('g-2', ['p1', 'p2']);
    await groups.setRole('g-1', 'user:alice', 'viewer');
    await groups.setRole('g-2', 'user:alice', 'operator');

    expect(groups.reach('p1', 'user:alice')).toMatchObject({
      role: 'operator',
      group: { id: 'g-2' },
    });
    expect(groups.reach('p3', 'user:alice')).toBeUndefined();
    expect(groups.reach('p1', 'user:bob')).toBeUndefined();
    expect(groups.groupsOf('p1').map((group) => group.id)).toEqual([
      'g-1',
      'g-2',
    ]);
    // By name: Annex before Showroom.
    expect(
      groups
        .heldBy('user:alice')
        .map((held) => `${held.group.name} ${held.role}`),
    ).toEqual(['Annex operator', 'Showroom viewer']);
  });

  it('names the groups of a printer whose roles it may not read', async () => {
    const { client } = stubServer({ refuseRoles: ['g-2'] });
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');
    await groups.create('Annex');
    await groups.add('g-1', ['p1']);
    await groups.add('g-2', ['p1']);

    expect(groups.unread('p1').map((group) => group.id)).toEqual(['g-2']);
  });

  it('leaves the org edge out of the roles a group shows', async () => {
    const { client } = stubServer();
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');

    expect(groups.roles('g-1').map((grant) => grant.relation)).toEqual([]);
  });

  it('does not ask for the roles of a group it does not administer', async () => {
    const { client } = stubServer({ refuseRoles: ['g-1'] });
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');

    expect(groups.items).toHaveLength(1);
    expect(groups.roles('g-1')).toEqual([]);
    expect(groups.error).toBeUndefined();
  });

  it('keeps the refusal of a write by its code', async () => {
    const { client } = stubServer({ refuseWrites: true });
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');

    await groups.place('g-1', 'p1', true);

    expect(groups.error?.code).toBe('ACCESS_DENIED');
    expect(groups.writing).toBe(false);
  });

  it('makes a group the default and says whether to adopt', async () => {
    const { client, writes } = stubServer();
    const groups = new PrinterGroups(client);
    await groups.create('Pool');

    await groups.setDefault('g-1', true);

    expect(writes).toContain('default g-1 true');

    await groups.clearDefault('g-1');
    expect(writes).toContain('clear g-1');
  });

  it('sets the role new people get through the default and nothing else', async () => {
    const { client, writes } = stubServer();
    const groups = new PrinterGroups(client);
    await groups.create('Pool');

    await groups.setNewPersonRole('g-1', 'operator');
    await groups.setNewPersonRole('g-1', 'none');

    expect(writes).toEqual([
      'create Pool',
      'default g-1 undefined new people operator',
      'default g-1 undefined new people none',
    ]);
  });

  it('renames and deletes a group', async () => {
    const { client } = stubServer();
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');

    await groups.rename('g-1', 'Lab');
    expect(groups.items[0]?.name).toBe('Lab');

    await groups.remove('g-1');
    expect(groups.items).toEqual([]);
  });

  it('forgets what it read on reset', async () => {
    const { client } = stubServer();
    const groups = new PrinterGroups(client);
    await groups.create('Showroom');

    groups.reset();

    expect(groups.items).toEqual([]);
    expect(groups.loaded).toBe(false);
  });
});
