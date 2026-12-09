// The address field starts from the one rule for the printer address: a
// loopback or .local page offers the server's first network address, and a
// container, which knows none of its own, leaves the field empty.
import { describe, expect, it } from 'vitest';
import { page as screen } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { type SetupConfiguration, SetupFlow } from '../../data';
import { SetupDraft } from './setup-draft.svelte';
import StepEncryption from './step-encryption.svelte';
import { addWizardTexts } from './texts';

addWizardTexts();

const contract = (hosts: string[], contained = false): SetupConfiguration => ({
  config_file: { path: '/srv/config/config.yaml', exists: true },
  setup_file: { path: '/srv/config/config.d/setup.yaml', exists: false },
  keys: [],
  storage: { root: '/srv/storage', declared: false },
  hosts,
  contained,
  printers: true,
  printers_tls: false,
});

const open = async (url: string, hosts: string[], contained = false) => {
  const draft = new SetupDraft(null, null);
  await render(StepEncryption, {
    props: {
      draft,
      flow: new SetupFlow({} as never),
      contract: contract(hosts, contained),
      docsHref: undefined,
      showErrors: false,
      page: new URL(url),
    },
  });

  return draft;
};

describe('StepEncryption address prefill', () => {
  it('offers the first network address for a page opened at localhost', async () => {
    const draft = await open('http://localhost:8080', ['192.168.1.50']);

    expect(draft.encryption.printerHost).toBe('192.168.1.50');
    await expect
      .element(screen.getByText(/may not resolve a name that ends in \.local/u))
      .not.toBeInTheDocument();
  });

  it('offers the detected address for a .local page and says a printer may not resolve the name', async () => {
    const draft = await open('http://t36.local:8080', ['192.168.1.50']);

    expect(draft.encryption.printerHost).toBe('192.168.1.50');
    await expect
      .element(screen.getByText(/may not resolve a name that ends in \.local/u))
      .toBeVisible();
  });

  it('leaves the field empty for localhost in a container, never offering a 172.x address', async () => {
    const draft = await open('http://localhost:8080', ['172.17.0.2'], true);

    expect(draft.encryption.printerHost).toBe('');
  });

  it("keeps the page's own host when a printer can reach it", async () => {
    const draft = await open('http://192.168.1.77:8080', ['192.168.1.50']);

    expect(draft.encryption.printerHost).toBe('192.168.1.77');
  });
});
