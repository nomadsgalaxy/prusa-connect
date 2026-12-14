// The address field starts from the one rule for the printer address: a
// loopback or .local page offers the server's first network address, and a
// container, which knows none of its own, leaves the field empty.
import { describe, expect, it } from 'vitest';
import { page as screen } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { type SetupConfiguration, SetupFlow, type SetupKey } from '../../data';
import { SetupDraft } from './setup-draft.svelte';
import StepEncryption from './step-encryption.svelte';
import { addWizardTexts } from './texts';

addWizardTexts();

const contract = (
  hosts: string[],
  contained = false,
  keys: SetupKey[] = [],
): SetupConfiguration => ({
  config_file: { path: '/srv/config/config.yaml', exists: true },
  setup_file: { path: '/srv/config/config.d/setup.yaml', exists: false },
  keys,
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

const lockedKey = (path: string, value: string): SetupKey => ({
  path,
  group: 'api',
  level: 'advanced',
  kind: 'text',
  default: null,
  choices: [],
  doc: '',
  secret: false,
  locked: true,
  value,
  reference: `config/#key-${path}`,
});

const openLocked = async (
  keys: SetupKey[],
  draft = new SetupDraft(null, null),
) => {
  await render(StepEncryption, {
    props: {
      draft,
      flow: new SetupFlow({} as never),
      contract: contract(['192.168.1.50'], false, keys),
      docsHref: undefined,
      showErrors: true,
      page: new URL('http://192.168.1.50:8080'),
    },
  });
};

describe('StepEncryption with web encryption set in the file', () => {
  const both = [
    lockedKey('core.api.tls.certificate', '/etc/web.crt'),
    lockedKey('core.api.tls.key', '/etc/web.key'),
  ];

  it('shows the file paths read-only with the note and no way to generate', async () => {
    await openLocked(both);

    const web = screen.getByRole('switch', { name: /Encrypt the web app/u });
    await expect.element(web).toBeDisabled();
    await expect.element(web).toBeChecked();
    await expect
      .element(screen.getByLabelText('Certificate file'))
      .toHaveAttribute('readonly');
    await expect
      .element(screen.getByLabelText('Key file'))
      .toHaveAttribute('readonly');
    await expect
      .element(
        screen.getByText(
          /Your configuration file \/srv\/config\/config\.yaml sets the certificate and key/u,
        ),
      )
      .toBeVisible();
    await expect
      .element(screen.getByText(/Set in \/srv\/config\/config\.yaml/u))
      .not.toBeInTheDocument();
    await expect
      .element(screen.getByText(/Create certificates for me/u))
      .not.toBeInTheDocument();
  });

  it('shows a disabled switch that is off and says the file decides', async () => {
    await openLocked([
      lockedKey('core.api.tls.certificate', ''),
      lockedKey('core.api.tls.key', ''),
    ]);

    const web = screen.getByRole('switch', { name: /Encrypt the web app/u });
    await expect.element(web).toBeDisabled();
    await expect.element(web).not.toBeChecked();
    await expect
      .element(screen.getByText(/turns web encryption off/u))
      .toBeVisible();
  });

  it('shows the file when a saved draft chose to generate certificates', async () => {
    const draft = new SetupDraft(null, null);
    draft.encrypt({ web: true, webSource: 'generate' });
    await openLocked(both, draft);

    await expect
      .element(screen.getByLabelText('Certificate file'))
      .toBeVisible();
    await expect
      .element(screen.getByText(/Create certificates for me/u))
      .not.toBeInTheDocument();
  });
});
