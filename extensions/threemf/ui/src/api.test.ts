import { PrusaConnect } from '@prusa/connect';
import { describe, expect, it } from 'vitest';

import { projectsOn } from './api';

describe('the addresses the module builds', () => {
  it('put a plate thumbnail under the namespace the module is installed under', () => {
    const client = new PrusaConnect({ auth: { kind: 'session' } });
    const installed = 'com.example.fork.threemf';

    const address = projectsOn(client, installed).thumbnailUrl(
      'local',
      'projects/box.3mf',
      2,
    );

    expect(address).toBe(
      `${client.url}/api/v1/modules/${installed}/project/thumbnail` +
        '?storage=local&path=projects%2Fbox.3mf&index=2',
    );
  });
});
