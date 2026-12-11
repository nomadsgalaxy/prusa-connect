import { describe, expect, it } from 'vitest';

import { spoolsOn } from './spools';
import { stubHost } from './test/host';

const pathOf = (url: string): string =>
  new URL(url, 'http://module.test').pathname;

describe('the routes the module calls', () => {
  it('go to the namespace the module is installed under', async () => {
    const installed = 'com.example.fork.spools';
    const stub = stubHost(
      [{ status: 200, body: { spools: [] } }],
      'user:demo',
      installed,
    );

    await spoolsOn(stub.host).list();

    expect(stub.calls.map((call) => pathOf(call.url))).toEqual([
      `/api/v1/modules/${installed}/spools`,
    ]);
  });
});
