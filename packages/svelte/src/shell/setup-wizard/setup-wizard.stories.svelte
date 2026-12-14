<!--
  The wizard as the first page of a server never set up. The steps after the
  setup code need the configuration that code unlocks, so the client here
  refuses every code and the story ends at the code step. The wizard keeps
  its step in the browser, so a reload opens the step last reached. The
  history block of the storage step is drawn on its own for the same reason.

  Omitted Back From Summary: it needs the steps after the code step.
-->
<script module lang="ts">
  import { defineMeta } from '@storybook/addon-svelte-csf';

  import {
    type SetupConfiguration,
    SetupFlow,
    type SetupKey,
    type SetupWizardClient,
  } from '../../data';
  import HistoryBlock from './history-block.svelte';
  import { SetupDraft } from './setup-draft.svelte';
  import SetupWizard from './setup-wizard.svelte';
  import StepEncryption from './step-encryption.svelte';
  import StepWait from './step-wait.svelte';

  const { Story } = defineMeta({
    title: 'Shell/SetupWizard',
    component: SetupWizard,
  });

  const refuse = (): Promise<never> =>
    Promise.reject(new Error('That setup code is not this server’s.'));

  const client = {
    getHealth: refuse,
    getSetup: refuse,
    recordSetup: refuse,
    getSetupConfiguration: refuse,
    checkSetupStorage: refuse,
    checkSetupOidc: refuse,
    createSetupCertificates: refuse,
  } as unknown as SetupWizardClient;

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

  // A configuration file that sets the web app's certificate and key.
  const fileContract = (
    certificate: string,
    key: string,
  ): SetupConfiguration => ({
    config_file: { path: '/srv/config/config.yaml', exists: true },
    setup_file: { path: '/srv/config/config.d/setup.yaml', exists: false },
    keys: [
      lockedKey('core.api.tls.certificate', certificate),
      lockedKey('core.api.tls.key', key),
    ],
    storage: { root: '/srv/storage', declared: false },
    hosts: ['192.168.1.50'],
    printers: true,
    printers_tls: false,
  });

  const ignore = (): void => undefined;
  const finish = (): Promise<void> => Promise.resolve();
</script>

<Story name="Welcome" asChild>
  <SetupWizard
    flow={new SetupFlow(client)}
    host="prusa-connect.lan"
    version="0.0.0-dev"
    docsHref="https://help.prusa3d.com"
    onlanguage={ignore}
    onfinish={finish}
  />
</Story>

<Story name="Last Attempt Failed" asChild>
  <SetupWizard
    flow={new SetupFlow(client)}
    host="prusa-connect.lan"
    version="0.0.0-dev"
    lastFailure="listen tcp :80: permission denied"
    onlanguage={ignore}
    onfinish={finish}
  />
</Story>

<!-- A new draft has the history on, so the note about SD card wear shows. -->
<Story name="History On" asChild>
  <div class="max-w-xl p-6">
    <HistoryBlock draft={new SetupDraft(null, null)} />
  </div>
</Story>

<!-- The file sets the web certificate: both paths are shown fixed. -->
<Story name="Encryption Web Set In File" asChild>
  <div class="max-w-xl p-6">
    <StepEncryption
      draft={new SetupDraft(null, null)}
      flow={new SetupFlow(client)}
      contract={fileContract('/etc/prusa/web.crt', '/etc/prusa/web.key')}
      docsHref={undefined}
      showErrors={false}
      page={new URL('https://192.168.1.50:8080')}
    />
  </div>
</Story>

<!-- The file leaves the certificate empty: web encryption is off and fixed. -->
<Story name="Encryption Web Off In File" asChild>
  <div class="max-w-xl p-6">
    <StepEncryption
      draft={new SetupDraft(null, null)}
      flow={new SetupFlow(client)}
      contract={fileContract('', '')}
      docsHref={undefined}
      showErrors={false}
      page={new URL('http://192.168.1.50:8080')}
    />
  </div>
</Story>

<!-- The page polls the new HTTPS address; the help has not appeared yet. -->
<Story name="Wait On HTTPS" asChild>
  <div class="max-w-xl p-6">
    <StepWait
      phase="following"
      elapsed={0.05}
      moves="https://192.168.1.50:8080"
      certificates={undefined}
      busy={false}
      failure={undefined}
      webOff={false}
      onretry={ignore}
      onedit={ignore}
      onfinish={ignore}
    />
  </div>
</Story>

<!-- A few seconds in: how to trust the certificate and how to turn HTTPS off. -->
<Story name="Wait On HTTPS With Help" asChild>
  <div class="max-w-xl p-6">
    <StepWait
      phase="following"
      elapsed={0.3}
      moves="https://192.168.1.50:8080"
      certificates={undefined}
      busy={false}
      failure={undefined}
      webOff={false}
      onretry={ignore}
      onedit={ignore}
      onfinish={ignore}
    />
  </div>
</Story>

<!-- The deadline passed: the page says so and keeps the help and the link. -->
<Story name="HTTPS Unreachable" asChild>
  <div class="max-w-xl p-6">
    <StepWait
      phase="unreachable"
      elapsed={1}
      moves="https://192.168.1.50:8080"
      certificates={undefined}
      busy={false}
      failure={undefined}
      webOff={false}
      onretry={ignore}
      onedit={ignore}
      onfinish={ignore}
    />
  </div>
</Story>
