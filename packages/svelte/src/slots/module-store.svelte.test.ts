import { describe, expect, it, vi } from 'vitest';

import { fakeStorage } from '../test/fakes';
import {
  createModuleStore,
  forgetModuleCaches,
  type ModuleStateClient,
  storeKeyPrefix,
} from './module-store.svelte';

describe('ModuleStore', () => {
  it('reads back only what its own namespace wrote', () => {
    const { storage } = fakeStorage({
      [`${storeKeyPrefix('spools')}unit`]: 'grams',
      [`${storeKeyPrefix('other')}unit`]: 'metres',
      unrelated: 'kept',
    });

    const store = createModuleStore('spools', { storage });

    expect(store.keys()).toEqual(['unit']);
    expect(store.get('unit')).toBe('grams');
  });

  it('writes under the namespace prefix and leaves another module alone', () => {
    const { storage, map } = fakeStorage({
      [`${storeKeyPrefix('other')}unit`]: 'metres',
    });
    const store = createModuleStore('spools', { storage });

    store.set('unit', 'grams');

    expect(map.get(`${storeKeyPrefix('spools')}unit`)).toBe('grams');
    expect(map.get(`${storeKeyPrefix('other')}unit`)).toBe('metres');
  });

  it('rejects an empty key, and nothing is persisted', () => {
    const { storage, map } = fakeStorage();
    const store = createModuleStore('spools', { storage });

    store.set('', 'nowhere');

    expect(store.keys()).toEqual([]);
    expect(map.size).toBe(0);
  });

  it('deletes a record from the store and from storage', () => {
    const { storage, map } = fakeStorage();
    const store = createModuleStore('spools', { storage });
    store.set('unit', 'grams');

    store.delete('unit');

    expect(store.get('unit')).toBeUndefined();
    expect(map.size).toBe(0);
  });

  it('remembers nothing when there is no storage', () => {
    const store = createModuleStore('spools', { storage: null });

    store.set('unit', 'grams');

    expect(store.get('unit')).toBe('grams');
    expect(store.namespace).toBe('spools');
  });
});

// Everyone who signs in on one browser shares its `localStorage`.
describe('ModuleStore for two people on one browser', () => {
  it('keeps each person records apart', () => {
    const { storage } = fakeStorage();
    const ada = createModuleStore('spools', { storage, person: 'user:ada' });
    ada.set('unit', 'grams');

    const grace = createModuleStore('spools', {
      storage,
      person: 'user:grace',
    });
    const nobody = createModuleStore('spools', { storage });

    expect(grace.keys()).toEqual([]);
    expect(nobody.keys()).toEqual([]);
    expect(
      createModuleStore('spools', { storage, person: 'user:ada' }).get('unit'),
    ).toBe('grams');
  });

  it('forgets every cached record of every person, and nothing else', () => {
    const { storage, map } = fakeStorage({ unrelated: 'kept' });
    createModuleStore('spools', { storage, person: 'user:ada' }).set(
      'unit',
      'grams',
    );
    createModuleStore('other', { storage, person: 'user:grace' }).set(
      'unit',
      'metres',
    );

    forgetModuleCaches(storage);

    expect([...map.keys()]).toEqual(['unrelated']);
  });

  it('writes nothing to the cache once it is closed', async () => {
    const { storage, map } = fakeStorage();
    let answer: (() => void) | undefined;
    const client: ModuleStateClient = {
      listModuleState: () =>
        new Promise((resolve) => {
          answer = () => {
            resolve({ items: ['unit'] });
          };
        }),
      getModuleState: () => Promise.resolve({ key: 'unit', value: 'grams' }),
      putModuleState: () => Promise.resolve({ key: 'unit', value: 'grams' }),
      deleteModuleState: () => Promise.resolve(),
    };
    const store = createModuleStore('spools', {
      storage,
      client,
      person: 'user:ada',
    });

    store.close();
    answer?.();
    await store.ready();

    expect(map.size).toBe(0);
    expect(store.keys()).toEqual([]);
  });
});

describe('ModuleStore once closed', () => {
  // A closed store belongs to the person who left. A late write from their
  // module would reach the server with the next person's cookie.
  it('sends no write or delete to the server', async () => {
    const calls: string[] = [];
    const client: ModuleStateClient = {
      listModuleState: () => Promise.resolve({ items: ['unit'] }),
      getModuleState: () => Promise.resolve({ key: 'unit', value: 'grams' }),
      putModuleState: () => {
        calls.push('put');

        return Promise.resolve({ key: 'unit', value: 'metres' });
      },
      deleteModuleState: () => {
        calls.push('delete');

        return Promise.resolve();
      },
    };
    const { storage, map } = fakeStorage();
    const store = createModuleStore('spools', {
      storage,
      client,
      person: 'user:ada',
    });
    await store.ready();

    store.close();
    store.set('unit', 'metres');
    store.delete('unit');

    expect(calls).toEqual([]);
    expect(map.size).toBe(1);
  });
});

describe('ModuleStore status', () => {
  const clientWith = (
    over: Partial<ModuleStateClient> = {},
  ): ModuleStateClient => ({
    listModuleState: () => Promise.resolve({ items: [] }),
    getModuleState: () => Promise.resolve({ key: 'unit', value: 'grams' }),
    putModuleState: () => Promise.resolve({ key: 'unit', value: 'grams' }),
    deleteModuleState: () => Promise.resolve(),
    ...over,
  });

  it('is loaded at once when there is no client to read from', () => {
    const store = createModuleStore('spools', { storage: null });

    expect(store.loaded).toBe(true);
  });

  it('is not loaded until the first read has answered', async () => {
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith(),
    });

    expect(store.loaded).toBe(false);
    await store.ready();

    expect(store.loaded).toBe(true);
    expect(store.error).toBeUndefined();
  });

  it('puts a refused write back, sets error, and clears it on the next success', async () => {
    let refuse = true;
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        putModuleState: () =>
          refuse
            ? Promise.reject(new Error('refused'))
            : Promise.resolve({ key: 'unit', value: 'metres' }),
      }),
    });
    await store.ready();

    store.set('unit', 'grams');
    await vi.waitFor(() => {
      expect(store.error?.message).toBe('refused');
    });
    expect(store.get('unit')).toBeUndefined();

    refuse = false;
    store.set('unit', 'metres');
    await vi.waitFor(() => {
      expect(store.error).toBeUndefined();
    });
    expect(store.get('unit')).toBe('metres');
  });

  it('keeps the error of a failed first read through a successful write', async () => {
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        listModuleState: () => Promise.reject(new Error('unreachable')),
      }),
    });
    await store.ready();

    expect(store.loaded).toBe(true);
    expect(store.error?.message).toBe('unreachable');

    store.set('unit', 'grams');
    await new Promise((resolve) => setTimeout(resolve, 0));

    expect(store.get('unit')).toBe('grams');
    expect(store.error?.message).toBe('unreachable');
  });

  const deferred = <T>() => {
    let resolve!: (value: T) => void;
    let reject!: (reason: Error) => void;
    const promise = new Promise<T>((ok, no) => {
      resolve = ok;
      reject = no;
    });

    return { promise, resolve, reject };
  };
  const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

  it('keeps a newer write to the same key when an older one is refused', async () => {
    const first = deferred<{ key: string; value: string }>();
    const second = deferred<{ key: string; value: string }>();
    const answers = [first, second];
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        putModuleState: () => (answers.shift() ?? second).promise,
      }),
    });
    await store.ready();

    store.set('unit', 'a');
    store.set('unit', 'b');
    first.reject(new Error('refused a'));
    await settle();
    second.resolve({ key: 'unit', value: 'b' });
    await settle();

    expect(store.get('unit')).toBe('b');
    expect(store.error?.message).toBe('refused a');
  });

  it('puts back the value before both writes when both are refused', async () => {
    const first = deferred<{ key: string; value: string }>();
    const second = deferred<{ key: string; value: string }>();
    const answers = [first, second];
    const { storage } = fakeStorage({
      [`${storeKeyPrefix('spools')}unit`]: 'grams',
    });
    const store = createModuleStore('spools', {
      storage,
      client: clientWith({
        listModuleState: () => Promise.resolve({ items: ['unit'] }),
        putModuleState: () => (answers.shift() ?? second).promise,
      }),
    });
    await store.ready();

    store.set('unit', 'a');
    store.set('unit', 'b');
    first.reject(new Error('refused a'));
    await settle();
    second.reject(new Error('refused b'));
    await settle();

    expect(store.get('unit')).toBe('grams');
    expect(store.error?.message).toBe('refused b');
  });

  it('puts back the value before both writes when the newer is refused first', async () => {
    const first = deferred<{ key: string; value: string }>();
    const second = deferred<{ key: string; value: string }>();
    const answers = [first, second];
    const { storage } = fakeStorage({
      [`${storeKeyPrefix('spools')}unit`]: 'grams',
    });
    const store = createModuleStore('spools', {
      storage,
      client: clientWith({
        listModuleState: () => Promise.resolve({ items: ['unit'] }),
        putModuleState: () => (answers.shift() ?? second).promise,
      }),
    });
    await store.ready();

    store.set('unit', 'a');
    store.set('unit', 'b');
    second.reject(new Error('refused b'));
    await settle();
    first.reject(new Error('refused a'));
    await settle();

    expect(store.get('unit')).toBe('grams');
    expect(store.error?.message).toBe('refused a');
  });

  it('puts nothing back for an older write refused after a newer one succeeded', async () => {
    const first = deferred<{ key: string; value: string }>();
    const second = deferred<{ key: string; value: string }>();
    const answers = [first, second];
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        putModuleState: () => (answers.shift() ?? second).promise,
      }),
    });
    await store.ready();

    store.set('unit', 'a');
    store.set('unit', 'b');
    second.resolve({ key: 'unit', value: 'b' });
    await settle();
    first.reject(new Error('refused a'));
    await settle();

    expect(store.get('unit')).toBe('b');
  });

  it('puts a refused delete back and sets error', async () => {
    const { storage, map } = fakeStorage({
      [`${storeKeyPrefix('spools')}unit`]: 'grams',
    });
    const store = createModuleStore('spools', {
      storage,
      client: clientWith({
        listModuleState: () => Promise.resolve({ items: ['unit'] }),
        deleteModuleState: () => Promise.reject(new Error('refused')),
      }),
    });
    await store.ready();

    store.delete('unit');
    await vi.waitFor(() => {
      expect(store.error?.message).toBe('refused');
    });

    expect(store.get('unit')).toBe('grams');
    expect(map.get(`${storeKeyPrefix('spools')}unit`)).toBe('grams');
  });

  it('sets error for an invalid key and clears it on the next successful write', async () => {
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith(),
    });
    await store.ready();

    store.set('Bad Key', 'x');
    expect(store.error?.message).toContain('Bad Key');

    store.set('unit', 'grams');
    await vi.waitFor(() => {
      expect(store.error).toBeUndefined();
    });
  });

  it('shows the read error again once a later write error is cleared', async () => {
    let refuse = true;
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        listModuleState: () => Promise.reject(new Error('unreachable')),
        putModuleState: () =>
          refuse
            ? Promise.reject(new Error('refused'))
            : Promise.resolve({ key: 'unit', value: 'g' }),
      }),
    });
    await store.ready();

    store.set('Bad Key', 'x');
    expect(store.error?.message).toContain('Bad Key');

    refuse = false;
    store.set('unit', 'g');
    await settle();

    expect(store.error?.message).toBe('unreachable');
  });

  it('keeps the error of a write refused during the first read', async () => {
    const listing = deferred<{ items: string[] }>();
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        listModuleState: () => listing.promise,
        putModuleState: () => Promise.reject(new Error('refused')),
      }),
    });

    store.set('unit', 'x');
    await settle();
    listing.resolve({ items: [] });
    await store.ready();

    expect(store.error?.message).toBe('refused');
    expect(store.get('unit')).toBeUndefined();
  });

  it('keeps a write accepted during the first read over the listing', async () => {
    const listing = deferred<{ items: string[] }>();
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        listModuleState: () => listing.promise,
        getModuleState: () => Promise.resolve({ key: 'unit', value: 'old' }),
        putModuleState: () => Promise.resolve({ key: 'unit', value: 'x' }),
      }),
    });

    store.set('unit', 'x');
    await settle();
    listing.resolve({ items: ['unit'] });
    await store.ready();

    expect(store.get('unit')).toBe('x');
    expect(store.error).toBeUndefined();
  });

  it('keeps a delete made during the first read over the listing', async () => {
    const listing = deferred<{ items: string[] }>();
    const { storage } = fakeStorage({
      [`${storeKeyPrefix('spools')}unit`]: 'grams',
    });
    const store = createModuleStore('spools', {
      storage,
      client: clientWith({
        listModuleState: () => listing.promise,
        getModuleState: () => Promise.resolve({ key: 'unit', value: 'old' }),
      }),
    });

    store.delete('unit');
    await settle();
    listing.resolve({ items: ['unit'] });
    await store.ready();

    expect(store.get('unit')).toBeUndefined();
  });

  it('puts back the accepted write, not the listing, when a later write in the first read is refused', async () => {
    const listing = deferred<{ items: string[] }>();
    const second = deferred<{ key: string; value: string }>();
    const answers = [
      Promise.resolve({ key: 'unit', value: 'a' }),
      second.promise,
    ];
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        listModuleState: () => listing.promise,
        getModuleState: () => Promise.resolve({ key: 'unit', value: 'old' }),
        putModuleState: () =>
          answers.shift() ?? Promise.resolve({ key: 'unit', value: '' }),
      }),
    });

    store.set('unit', 'a');
    await settle();
    store.set('unit', 'b');
    listing.resolve({ items: ['unit'] });
    await store.ready();
    second.reject(new Error('refused b'));
    await settle();

    expect(store.get('unit')).toBe('a');
    expect(store.error?.message).toBe('refused b');
  });

  it('puts a write back after a failed first read when it is refused', async () => {
    const { storage } = fakeStorage({
      [`${storeKeyPrefix('spools')}unit`]: 'grams',
    });
    const listing = deferred<{ items: string[] }>();
    const put = deferred<{ key: string; value: string }>();
    const store = createModuleStore('spools', {
      storage,
      client: clientWith({
        listModuleState: () => listing.promise,
        putModuleState: () => put.promise,
      }),
    });

    store.set('unit', 'x');
    listing.reject(new Error('unreachable'));
    await store.ready();
    put.reject(new Error('refused'));
    await settle();

    expect(store.get('unit')).toBe('grams');
    expect(store.error?.message).toBe('refused');
  });

  it('keeps a delete when the older write to the key is refused', async () => {
    const put = deferred<{ key: string; value: string }>();
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({ putModuleState: () => put.promise }),
    });
    await store.ready();

    store.set('unit', 'a');
    store.delete('unit');
    put.reject(new Error('refused'));
    await settle();

    expect(store.get('unit')).toBeUndefined();
  });

  it('keeps a write when the older delete of the key is refused', async () => {
    const del = deferred<undefined>();
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        listModuleState: () => Promise.resolve({ items: ['unit'] }),
        getModuleState: () => Promise.resolve({ key: 'unit', value: 'old' }),
        deleteModuleState: () => del.promise,
      }),
    });
    await store.ready();

    store.delete('unit');
    store.set('unit', 'a');
    del.reject(new Error('refused'));
    await settle();

    expect(store.get('unit')).toBe('a');
  });

  it('keeps the last of three writes when the middle one is refused', async () => {
    const answers = [
      deferred<{ key: string; value: string }>(),
      deferred<{ key: string; value: string }>(),
      deferred<{ key: string; value: string }>(),
    ];
    const queue = [...answers];
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        putModuleState: () => (queue.shift() ?? answers[2]!).promise,
      }),
    });
    await store.ready();

    store.set('unit', 'a');
    store.set('unit', 'b');
    store.set('unit', 'c');
    answers[1]!.reject(new Error('refused b'));
    await settle();
    answers[2]!.resolve({ key: 'unit', value: 'c' });
    answers[0]!.resolve({ key: 'unit', value: 'a' });
    await settle();

    expect(store.get('unit')).toBe('c');
  });

  it('clears an invalid-key error on a valid write when there is no client', () => {
    const store = createModuleStore('spools', { storage: null });

    store.set('Bad Key', 'x');
    expect(store.error?.message).toContain('Bad Key');

    store.set('unit', 'grams');

    expect(store.error).toBeUndefined();
    expect(store.get('unit')).toBe('grams');
  });

  it('resolves ready with no error when it is closed during the first read', async () => {
    let answer: (() => void) | undefined;
    const store = createModuleStore('spools', {
      storage: null,
      client: clientWith({
        listModuleState: () =>
          new Promise((_, reject) => {
            answer = () => {
              reject(new Error('late'));
            };
          }),
      }),
    });

    store.close();
    answer?.();
    await store.ready();

    expect(store.error).toBeUndefined();
  });
});
