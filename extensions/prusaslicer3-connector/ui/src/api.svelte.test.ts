import { PrusaConnect } from '@prusa/connect';
import { describe, expect, it } from 'vitest';

import { apiOn } from './api';

const FORK = 'com.example.fork.prusaslicer3-connector';

/** A host over a fetch that records the path of each call. */
const hostOver = () => {
  const paths: string[] = [];
  const client = new PrusaConnect({
    auth: { kind: 'session' },
    retryDelay: 0,
    fetch: (input) => {
      const address = input instanceof Request ? input.url : String(input);
      paths.push(new URL(address, 'http://module.test').pathname);

      return Promise.resolve(
        new Response('{}', {
          status: 200,
          headers: { 'content-type': 'application/json' },
        }),
      );
    },
  });

  return { host: { client, namespace: FORK }, paths };
};

describe('the routes the module calls', () => {
  it('go to the namespace the module is installed under', async () => {
    const { host, paths } = hostOver();

    await apiOn(host).listSlicerPrinters();

    expect(paths).toEqual([
      `/api/v1/modules/${FORK}/connect/slicer/v2/printers`,
    ]);
  });
});
