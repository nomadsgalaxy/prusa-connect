import { describe, expect, it } from 'vitest';

import { PrinterAddressStore } from './printer-address.svelte';
import type {
  PrinterAddressClient,
  PrinterAddressState,
} from './services/printer-address';
import { StubApiError, stubPrinterAddress } from './stubs';

const AUTOMATIC: PrinterAddressState = {
  source: 'automatic',
  hosts: [{ address: '192.168.1.9', interface: 'eth0', kind: 'network' }],
  contained: false,
};

describe('PrinterAddressStore', () => {
  it('starts unread, with no error', () => {
    const store = new PrinterAddressStore(stubPrinterAddress(AUTOMATIC).client);

    expect(store.loaded).toBe(false);
    expect(store.state).toBeUndefined();
    expect(store.error).toBeUndefined();
  });

  it('reads the stored address, its source and the hosts', async () => {
    const store = new PrinterAddressStore(
      stubPrinterAddress({
        address: 'http://192.168.1.50:8080',
        source: 'setup',
        hosts: [
          { address: '192.168.1.9', interface: 'eth0', kind: 'network' },
          { address: '10.0.0.4', interface: 'eth1', kind: 'network' },
        ],
        contained: false,
      }).client,
    );

    await store.load();

    expect(store.loaded).toBe(true);
    expect(store.state?.address).toBe('http://192.168.1.50:8080');
    expect(store.state?.source).toBe('setup');
    expect(store.state?.hosts.map((host) => host.address)).toEqual([
      '192.168.1.9',
      '10.0.0.4',
    ]);
  });

  it('gives a second load the read already on its way', async () => {
    const { client, held } = stubPrinterAddress(AUTOMATIC);
    const store = new PrinterAddressStore(client);

    await Promise.all([store.load(), store.load()]);

    expect(held.reads).toBe(1);
  });

  it('keeps a failed read apart from one not made yet', async () => {
    const { client, held } = stubPrinterAddress(AUTOMATIC);
    client.getPrinterAddress = () =>
      Promise.reject(new StubApiError('core.authz/ACCESS_DENIED'));
    const store = new PrinterAddressStore(client);

    await store.load();

    expect(store.loaded).toBe(false);
    expect(store.error?.code).toBe('core.authz/ACCESS_DENIED');
    expect(held.written).toEqual([]);
  });

  it('shows a change once the server applied it', async () => {
    const { client, held } = stubPrinterAddress(AUTOMATIC);
    const store = new PrinterAddressStore(client);
    await store.load();

    const stored = await store.set('http://192.168.1.50:8080');

    expect(stored).toBe(true);
    expect(held.written).toEqual(['http://192.168.1.50:8080']);
    expect(store.state?.address).toBe('http://192.168.1.50:8080');
    expect(store.state?.source).toBe('settings');
    expect(store.saving).toBe(false);
  });

  it('keeps what the server holds after a refusal', async () => {
    const { client, held } = stubPrinterAddress(AUTOMATIC);
    held.refusal = new StubApiError('core.authz/ACCESS_DENIED');
    const store = new PrinterAddressStore(client);
    await store.load();

    const stored = await store.set('http://192.168.1.50:8080');

    expect(stored).toBe(false);
    expect(store.state).toEqual(AUTOMATIC);
    expect(store.error?.code).toBe('core.authz/ACCESS_DENIED');
    expect(store.saving).toBe(false);
  });

  it('drops a change asked for while another is on its way', async () => {
    let finish: (state: PrinterAddressState) => void = () => undefined;
    const written: string[] = [];
    const client: PrinterAddressClient = {
      getPrinterAddress: () => Promise.resolve(AUTOMATIC),
      setPrinterAddress: (request) => {
        written.push(request.body.address);

        return new Promise((resolve) => {
          finish = resolve;
        });
      },
    };
    const store = new PrinterAddressStore(client);

    const first = store.set('http://192.168.1.50:8080');
    const second = await store.set('http://10.0.0.4:8080');
    finish({
      ...AUTOMATIC,
      address: 'http://192.168.1.50:8080',
      source: 'settings',
    });
    await first;

    expect(second).toBe(false);
    expect(written).toEqual(['http://192.168.1.50:8080']);
  });

  it('keeps a change when a read sent before it answers after it', async () => {
    let answerRead: (state: PrinterAddressState) => void = () => undefined;
    const client: PrinterAddressClient = {
      getPrinterAddress: () =>
        new Promise((resolve) => {
          answerRead = resolve;
        }),
      setPrinterAddress: (request) =>
        Promise.resolve({
          ...AUTOMATIC,
          address: request.body.address,
          source: 'settings',
        }),
    };
    const store = new PrinterAddressStore(client);

    const read = store.load();
    await store.set('http://192.168.1.50:8080');
    answerRead(AUTOMATIC);
    await read;

    expect(store.state?.address).toBe('http://192.168.1.50:8080');
  });

  it('forgets everything on reset, and ignores a read still on its way', async () => {
    let answerRead: (state: PrinterAddressState) => void = () => undefined;
    const client: PrinterAddressClient = {
      getPrinterAddress: () =>
        new Promise((resolve) => {
          answerRead = resolve;
        }),
      setPrinterAddress: () => Promise.resolve(AUTOMATIC),
    };
    const store = new PrinterAddressStore(client);

    const read = store.load();
    store.reset();
    answerRead(AUTOMATIC);
    await read;

    expect(store.loaded).toBe(false);
  });
});
