// What the wizard hands the flow at the confirm: the decision after the
// operator's file has had its say, and the address to follow when the move
// only turns http into https (ADR-20261015-ejz rules 29, 32 and 36).
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import type {
  SetupConfiguration,
  SetupDecision,
  SetupKey,
  SetupWizardClient,
} from '../../data';
import { SetupFlow } from '../../data';
import { DRAFT_KEY, NO_ENCRYPTION } from './setup-draft.svelte';
import SetupWizard from './setup-wizard.svelte';
import { addWizardTexts } from './texts';

addWizardTexts();

const CODE = 'K7QD-3M9X-TP2A';

const keyOf = (path: string, extra: Partial<SetupKey> = {}): SetupKey => ({
  path,
  group: 'api',
  level: 'advanced',
  kind: 'text',
  default: '',
  choices: [],
  doc: '',
  secret: false,
  locked: false,
  reference: `config/#key-${path}`,
  ...extra,
});

/**
 * The listener keys, the web app listening on this page's own port, and the
 * keys the operator's file sets.
 */
const contractOf = (fromFile: SetupKey[] = []): SetupConfiguration => {
  const keys = [
    keyOf('core.api.addr', { default: `0.0.0.0:${location.port}` }),
    keyOf('core.api.tls.certificate'),
    keyOf('core.api.tls.key'),
  ].filter((key) => !fromFile.some((each) => each.path === key.path));

  return {
    config_file: { path: '/srv/config/config.yaml', exists: true },
    setup_file: { path: '/srv/config/config.d/setup.yaml', exists: false },
    keys: [...keys, ...fromFile],
    storage: { root: '/srv/storage', declared: true },
    hosts: [],
    printers: true,
    printers_tls: false,
  };
};

const lockedKey = (path: string, value: string): SetupKey =>
  keyOf(path, { locked: true, value });

/** The wizard on its summary, with the answers a person left in the draft. */
const confirmed = async (
  contract: SetupConfiguration,
  web: boolean,
): Promise<ReturnType<typeof vi.fn>> => {
  localStorage.setItem(
    DRAFT_KEY,
    JSON.stringify({
      step: 'summary',
      visited: ['summary'],
      path: 'basic',
      mode: 'open',
      encryption: {
        ...NO_ENCRYPTION,
        web,
        webSource: 'own',
        webCertificate: web ? '/tls/web.pem' : '',
        webKey: web ? '/tls/web.key' : '',
      },
    }),
  );
  const client = {
    getSetupConfiguration: () => Promise.resolve(contract),
  } as unknown as SetupWizardClient;
  const flow = new SetupFlow(client);
  await flow.readContract(CODE);
  const confirm = vi.fn(() => Promise.resolve());
  vi.spyOn(flow, 'confirm').mockImplementation(confirm);

  await render(SetupWizard, {
    props: { flow, onlanguage: vi.fn(), onfinish: () => Promise.resolve() },
  });
  await page.getByRole('button', { name: 'Confirm and restart' }).click();

  return confirm;
};

const decisionOf = (confirm: ReturnType<typeof vi.fn>): SetupDecision => {
  const call = confirm.mock.calls[0] as unknown[] | undefined;

  return call?.[0] as SetupDecision;
};

beforeEach(() => {
  localStorage.clear();
});

afterEach(() => {
  localStorage.clear();
  vi.restoreAllMocks();
});

describe('the wizard confirm', () => {
  it('hands the flow the https address to probe when the move only adds TLS', async () => {
    const confirm = await confirmed(contractOf(), true);

    expect(confirm).toHaveBeenCalledOnce();
    expect(confirm.mock.calls[0]?.[1]).toBe(false);
    expect(confirm.mock.calls[0]?.[2]).toBe(`https://${location.host}`);
  });

  it('hands the flow nothing to probe when the page does not move', async () => {
    const confirm = await confirmed(contractOf(), false);

    expect(confirm.mock.calls[0]?.[1]).toBe(true);
    expect(confirm.mock.calls[0]?.[2]).toBeUndefined();
  });

  it('gives printers their own listener when the file encrypts the web app', async () => {
    const confirm = await confirmed(
      contractOf([
        lockedKey('core.api.tls.certificate', '/etc/tls/web.pem'),
        lockedKey('core.api.tls.key', '/etc/tls/web.key'),
      ]),
      false,
    );

    expect(decisionOf(confirm).printers).toEqual({ addr: ':8443' });
  });

  it('writes no web certificate answer over the keys the file sets', async () => {
    const confirm = await confirmed(
      contractOf([lockedKey('core.api.tls.certificate', '/etc/tls/web.pem')]),
      true,
    );

    const configuration = decisionOf(confirm).configuration ?? {};
    expect(configuration).not.toHaveProperty('core.api.tls.certificate');
    expect(configuration).not.toHaveProperty('core.api.tls.key');
  });
});
