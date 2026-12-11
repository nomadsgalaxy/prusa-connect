import { describe, expect, it } from 'vitest';

import { partsOn } from './parts';
import { EMPTY_OVERVIEW, stubHost } from './test/host';

describe('the routes the module calls', () => {
  it('go to the namespace the module is installed under', async () => {
    const installed = 'com.example.fork.parts';
    const stub = stubHost({
      routes: {
        [`GET /api/v1/modules/${installed}/overview`]: {
          status: 200,
          body: EMPTY_OVERVIEW,
        },
      },
    });

    await partsOn({ ...stub.host, namespace: installed }).overview();

    expect(stub.calls.map((call) => call.path)).toEqual([
      `/api/v1/modules/${installed}/overview`,
    ]);
  });
});
