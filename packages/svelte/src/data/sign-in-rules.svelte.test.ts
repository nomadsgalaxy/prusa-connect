import { describe, expect, it } from 'vitest';

import {
  type SignInReview,
  type SignInRule,
  SignInRules,
  type SignInRulesClient,
} from './sign-in-rules.svelte';
import { StubApiError } from './stubs';

/** A server holding rules and reviews, which records every write. */
const stubServer = (options: { refuse?: boolean } = {}) => {
  const rules: SignInRule[] = [
    {
      id: 'r-farm',
      idp_group: 'farm',
      device_group: 'g-1',
      role: 'operator',
      auto: false,
    },
  ];
  const reviews: SignInReview[] = [
    { principal: 'ann', rule_id: 'r-farm', state: 'approved' },
    { principal: 'bob', rule_id: 'r-farm', state: 'pending' },
  ];
  const writes: unknown[] = [];
  const refusal = () =>
    Promise.reject(new StubApiError('core.auth/ACCESS_DENIED'));

  const client: SignInRulesClient = {
    listSignInRules: () =>
      options.refuse
        ? refusal()
        : Promise.resolve({
            items: rules,
            reviews,
            groups_claim: 'groups',
            groups_from_ldap: false,
          }),
    createSignInRule: (request) => {
      writes.push(request.body);

      return options.refuse
        ? refusal()
        : Promise.resolve({
            ...request.body,
            id: 'r-new',
            device_group: request.body.device_group ?? '',
            auto: false,
          });
    },
    setSignInRule: (request) => {
      writes.push(request);

      return Promise.resolve(undefined);
    },
    deleteSignInRule: (request) => {
      writes.push(request.path);

      return Promise.resolve(undefined);
    },
    reviewSignInMatch: (request) => {
      writes.push(request);

      return Promise.resolve(undefined);
    },
  };

  return { client, writes };
};

describe('SignInRules', () => {
  it('reads the rules, the claim, and the pending people first', async () => {
    const rules = new SignInRules(stubServer().client);
    await rules.load();

    expect(rules.loaded).toBe(true);
    expect(rules.groupsClaim).toBe('groups');
    expect(rules.items.map((rule) => rule.id)).toEqual(['r-farm']);
    expect(rules.reviews.map((review) => review.principal)).toEqual([
      'bob',
      'ann',
    ]);
  });

  it('keeps a refused read as a fault and stays unloaded', async () => {
    const rules = new SignInRules(stubServer({ refuse: true }).client);
    await rules.load();

    expect(rules.loaded).toBe(false);
    expect(rules.error?.code).toBe('core.auth/ACCESS_DENIED');
  });

  it('trims the provider group and sends no printer group for admin', async () => {
    const { client, writes } = stubServer();
    const rules = new SignInRules(client);

    await rules.create({
      idpGroup: ' it-admins ',
      deviceGroup: 'g-1',
      role: 'admin',
      auto: true,
    });

    expect(writes).toEqual([
      { idp_group: 'it-admins', device_group: '', role: 'admin', auto: true },
    ]);
    expect(rules.writing).toBe(false);
  });

  it('sends a review by the rule and the person', async () => {
    const { client, writes } = stubServer();
    const rules = new SignInRules(client);
    await rules.load();

    const pending = rules.reviews[0];
    if (pending === undefined) throw new Error('no review read');
    await rules.review(pending, true);

    expect(writes).toEqual([
      {
        path: { rule_id: 'r-farm', principal: 'bob' },
        body: { approve: true },
      },
    ]);
  });
});
