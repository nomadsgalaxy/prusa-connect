import { describe, expect, it } from 'vitest';

import { materialsOn } from './api';
import { stubHost } from './test/host';

const pathOf = (url: string): string =>
  new URL(url, 'http://module.test').pathname;

describe('the routes the module calls', () => {
  it('go to the namespace the module is installed under', async () => {
    const installed = 'com.example.fork.materials';
    const stub = stubHost(
      [{ status: 200, body: { brands: [] } }],
      {},
      installed,
    );

    await materialsOn(stub.host).brands();

    expect(stub.calls.map((call) => pathOf(call.url))).toEqual([
      `/api/v1/modules/${installed}/catalogue/brands`,
    ]);
  });
});
