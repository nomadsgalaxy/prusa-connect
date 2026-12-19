// The sign-in group rules: a group at the identity provider gives a role on a
// printer group, or admin on the org. Only the org admin reads them.
import type { PrusaConnect } from '@prusa/connect';

import { type DataFault, faultOf } from './fault';

type Listing = Awaited<ReturnType<PrusaConnect['listSignInRules']>>;

/** One rule, as `list-sign-in-rules` answers it. */
export type SignInRule = NonNullable<Listing['items']>[number];

/** One person a reviewed rule matched. */
export type SignInReview = NonNullable<Listing['reviews']>[number];

/** The roles a rule gives, least power first. */
export const SIGN_IN_ROLES = [
  'viewer',
  'operator',
  'manager',
  'admin',
] as const;

export type SignInRole = (typeof SIGN_IN_ROLES)[number];

/** What a new rule needs. An empty provider group is the catch-all. */
export interface SignInRuleDraft {
  idpGroup: string;
  deviceGroup: string;
  role: SignInRole;
  auto: boolean;
}

/** What the sign-in rules store needs of the SDK. */
export type SignInRulesClient = Pick<
  PrusaConnect,
  | 'listSignInRules'
  | 'createSignInRule'
  | 'setSignInRule'
  | 'deleteSignInRule'
  | 'reviewSignInMatch'
>;

/**
 * A shared store, so a class (svelte-5.md). Like the printer groups it is not
 * optimistic: a change is drawn once the server applied it and the rules were
 * read again.
 */
export class SignInRules {
  readonly #client: SignInRulesClient;

  #items = $state.raw<readonly SignInRule[]>([]);
  #reviews = $state.raw<readonly SignInReview[]>([]);
  #claim = $state('');
  #fromLDAP = $state(false);
  #loaded = $state(false);
  #error = $state<DataFault | undefined>(undefined);
  #writing = $state(false);
  #resets = 0;

  constructor(client: SignInRulesClient) {
    this.#client = client;
  }

  get items(): readonly SignInRule[] {
    return this.#items;
  }

  /** Every person a reviewed rule matched, pending first. */
  get reviews(): readonly SignInReview[] {
    return this.#reviews;
  }

  /** The claim sign-ins read groups from. Empty means no rule applies. */
  get groupsClaim(): string {
    return this.#claim;
  }

  /** Whether sign-ins also read groups from an LDAP directory. */
  get groupsFromLDAP(): boolean {
    return this.#fromLDAP;
  }

  get loaded(): boolean {
    return this.#loaded;
  }

  get error(): DataFault | undefined {
    return this.#error;
  }

  get writing(): boolean {
    return this.#writing;
  }

  /** The rule one review is on. */
  ruleOf(review: SignInReview): SignInRule | undefined {
    return this.#items.find((rule) => rule.id === review.rule_id);
  }

  load(): Promise<void> {
    return this.#read();
  }

  async create(draft: SignInRuleDraft): Promise<void> {
    await this.#write(async () => {
      await this.#client.createSignInRule({
        body: {
          idp_group: draft.idpGroup.trim(),
          device_group: draft.role === 'admin' ? '' : draft.deviceGroup,
          role: draft.role,
          auto: draft.auto,
        },
      });
    });
  }

  async setAuto(id: string, auto: boolean): Promise<void> {
    await this.#write(async () => {
      await this.#client.setSignInRule({
        path: { rule_id: id },
        body: { auto },
      });
    });
  }

  async remove(id: string): Promise<void> {
    await this.#write(async () => {
      await this.#client.deleteSignInRule({ path: { rule_id: id } });
    });
  }

  async review(review: SignInReview, approve: boolean): Promise<void> {
    await this.#write(async () => {
      await this.#client.reviewSignInMatch({
        path: { rule_id: review.rule_id, principal: review.principal },
        body: { approve },
      });
    });
  }

  /** Forgets what this store read, when the person signed in changes. */
  reset(): void {
    this.#resets += 1;
    this.#items = [];
    this.#reviews = [];
    this.#claim = '';
    this.#fromLDAP = false;
    this.#loaded = false;
    this.#error = undefined;
    this.#writing = false;
  }

  async #write(run: () => Promise<void>): Promise<void> {
    if (this.#writing) return;

    const resets = this.#resets;
    this.#writing = true;
    this.#error = undefined;
    let refused: DataFault | undefined;
    try {
      await run();
    } catch (thrown) {
      refused = faultOf(thrown);
    }
    if (resets !== this.#resets) return;
    await this.#read();
    if (resets !== this.#resets) return;
    if (refused !== undefined) this.#error = refused;
    this.#writing = false;
  }

  async #read(): Promise<void> {
    const resets = this.#resets;
    try {
      const page = await this.#client.listSignInRules();
      if (resets !== this.#resets) return;
      this.#items = page.items ?? [];
      const order = { pending: 0, approved: 1, rejected: 2 } as const;
      this.#reviews = [...(page.reviews ?? [])].sort(
        (a, b) => order[a.state] - order[b.state],
      );
      this.#claim = page.groups_claim;
      this.#fromLDAP = page.groups_from_ldap;
      this.#loaded = true;
      this.#error = undefined;
    } catch (thrown) {
      if (resets === this.#resets) this.#error = faultOf(thrown);
    }
  }
}
