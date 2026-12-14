// What the encryption step adds to the confirm: the address printers dial,
// which stays unwritten while it is the one the server would choose itself,
// and is written once encryption gives printers a port of their own or the
// person names a port or a host, and the certificate an encrypted printer
// listener carries.
import { describe, expect, it } from 'vitest';

import type { SetupConfiguration, SetupKey } from '../../data';
import {
  effectiveEncryption,
  encryptionDecision,
  encryptionErrors,
  needsListener,
  webTlsFromFile,
} from './encryption';
import { stepIsComplete } from './checks';
import { NO_ENCRYPTION, SetupDraft } from './setup-draft.svelte';

// What the add-printer page would choose with nothing stored.
const AUTOMATIC = 'http://192.168.1.50:8080/';

const made = {
  web: ['/c/web.crt', '/c/web.key'] as [string, string],
  printer: ['/c/printer.crt', '/c/printer.key'] as [string, string],
};

describe('the encryption step', () => {
  it('writes no address while printers share the web listener and the host is the automatic one', () => {
    expect(
      encryptionDecision(
        { ...NO_ENCRYPTION, printerHost: '192.168.1.50' },
        ':8080',
        '8080',
        AUTOMATIC,
      ),
    ).toEqual({ answers: {} });
  });

  it('writes the automatic address in a container, where it follows nothing', () => {
    expect(
      encryptionDecision(
        { ...NO_ENCRYPTION, printerHost: '192.168.1.50' },
        ':8080',
        '8080',
        AUTOMATIC,
        true,
      ),
    ).toEqual({ answers: {}, printerAddress: 'http://192.168.1.50:8080' });
  });

  it('writes the address when a typed host differs from the automatic one', () => {
    expect(
      encryptionDecision(
        { ...NO_ENCRYPTION, printerHost: 'printserver.example.com' },
        ':8080',
        '8080',
        AUTOMATIC,
      ),
    ).toEqual({
      answers: {},
      printerAddress: 'http://printserver.example.com:8080',
    });
  });

  it('writes the address when the field names a port, even on the automatic host', () => {
    expect(
      encryptionDecision(
        { ...NO_ENCRYPTION, printerHost: '192.168.1.50:8080' },
        ':8080',
        '8080',
        AUTOMATIC,
      ).printerAddress,
    ).toBe('http://192.168.1.50:8080');
  });

  it('uses the web port the browser reaches when printers share its listener', () => {
    const unencrypted = {
      ...NO_ENCRYPTION,
      printerHost: '192.168.1.24',
    };
    expect(encryptionErrors(unencrypted, true).host).toBe('');
    expect(
      encryptionDecision(unencrypted, ':8080', '8481', AUTOMATIC)
        .printerAddress,
    ).toBe('http://192.168.1.24:8481');
  });

  it('lets a named port override both the web and printer listener ports', () => {
    const encrypted = {
      ...NO_ENCRYPTION,
      printers: true,
      made,
      printerHost: '192.168.1.24:9443',
    };
    expect(encryptionErrors(encrypted, true).host).toBe('');
    expect(
      encryptionDecision(encrypted, ':8080', '8481', AUTOMATIC),
    ).toMatchObject({
      printers: { addr: ':8443' },
      printerAddress: 'https://192.168.1.24:9443',
    });
  });

  it("names no address when the operator's file declares how printers connect", () => {
    expect(
      encryptionDecision(
        { ...NO_ENCRYPTION, web: true, made, printerHost: 'printserver.local' },
        undefined,
        undefined,
        AUTOMATIC,
      ).printerAddress,
    ).toBeUndefined();
  });

  it('refuses a loopback address, which on a printer is the printer itself', () => {
    for (const host of ['localhost', '127.0.0.1', '127.1.2.3', '::1']) {
      expect(
        encryptionErrors({ ...NO_ENCRYPTION, printerHost: host }, true).host,
      ).not.toBe('');
    }
    expect(
      encryptionErrors({ ...NO_ENCRYPTION, printerHost: '192.168.1.50' }, true)
        .host,
    ).toBe('');
    expect(
      encryptionErrors({ ...NO_ENCRYPTION, printerHost: '' }, false).host,
    ).toBe('');
  });

  it('refuses a host that carries a scheme, a path or more than a printer keeps', () => {
    for (const host of [
      'http://x',
      'http://192.168.1.50:8080',
      '192.168.1.50/p',
      '192.168.1.50:0',
      '192.168.1.50:65536',
      ':8080',
      'localhost:8080',
      'fe80::1',
      '[fe80::1]',
      '[fe80::1]:8481',
      'a-very-long-printserver.example',
      '0.0.0.0',
    ]) {
      expect(
        encryptionErrors({ ...NO_ENCRYPTION, printerHost: host }, true).host,
      ).not.toBe('');
    }
    for (const host of [
      'printserver.local',
      'b.cl.prusa3d.com',
      '192.168.1.50:8481',
    ]) {
      expect(
        encryptionErrors({ ...NO_ENCRYPTION, printerHost: host }, true).host,
      ).toBe('');
    }
  });

  it('gives printers a plain port of their own once the web app is encrypted', () => {
    const decision = encryptionDecision(
      {
        ...NO_ENCRYPTION,
        web: true,
        made,
        printerHost: 'printserver.local',
      },
      ':8080',
      '8481',
      AUTOMATIC,
    );

    expect(decision.answers).toEqual({
      'core.api.tls.certificate': '/c/web.crt',
      'core.api.tls.key': '/c/web.key',
    });
    expect(decision.printers).toEqual({ addr: ':8443' });
    expect(decision.printerAddress).toBe('http://printserver.local:8443');
  });

  it('encrypts the printers with the certificate the server made', () => {
    const decision = encryptionDecision(
      {
        ...NO_ENCRYPTION,
        printers: true,
        made,
        printerHost: '192.168.1.50',
      },
      ':8080',
      undefined,
      AUTOMATIC,
    );

    expect(decision.printers).toEqual({
      addr: ':8443',
      certificate: '/c/printer.crt',
      key: '/c/printer.key',
    });
    expect(decision.printerAddress).toBe('https://192.168.1.50:8443');
  });

  it('asks for certificates before it lets the person on', () => {
    const errors = encryptionErrors(
      {
        ...NO_ENCRYPTION,
        web: true,
        printerHost: 'x',
      },
      true,
    );

    expect(errors.web).not.toBe('');
    expect(
      encryptionErrors(
        { ...NO_ENCRYPTION, web: true, made, printerHost: 'x' },
        true,
      ).web,
    ).toBe('');
  });

  it('refuses a port written without its colon', () => {
    const errors = encryptionErrors(
      {
        ...NO_ENCRYPTION,
        printers: true,
        made,
        printerPort: '8443',
        printerHost: 'x',
      },
      true,
    );

    expect(errors.port).not.toBe('');
  });
});

const lockedKey = (path: string, value: unknown): SetupKey => ({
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

const fileContract = (...keys: SetupKey[]): SetupConfiguration => ({
  config_file: { path: '/srv/config/config.yaml', exists: true },
  setup_file: { path: '/srv/config/config.d/setup.yaml', exists: false },
  keys,
  storage: { root: '/srv/storage', declared: false },
  hosts: [],
  printers: true,
  printers_tls: false,
});

const CERT = 'core.api.tls.certificate';
const KEY = 'core.api.tls.key';
const bothSet = fileContract(
  lockedKey(CERT, '/etc/web.crt'),
  lockedKey(KEY, '/etc/web.key'),
);
const certOff = fileContract(lockedKey(CERT, ''), lockedKey(KEY, ''));

describe('web encryption set in the operator file', () => {
  it('reads both paths, or empty for a key the file leaves out', () => {
    expect(webTlsFromFile(bothSet)).toEqual({
      certificate: '/etc/web.crt',
      key: '/etc/web.key',
    });
    expect(
      webTlsFromFile(fileContract(lockedKey(CERT, '/etc/web.crt'))),
    ).toEqual({ certificate: '/etc/web.crt', key: '' });
    expect(webTlsFromFile(certOff)).toEqual({ certificate: '', key: '' });
    expect(webTlsFromFile(fileContract())).toBeUndefined();
    expect(webTlsFromFile(undefined)).toBeUndefined();
  });

  it('replaces a draft that chose to generate certificates', () => {
    const draft = {
      ...NO_ENCRYPTION,
      web: false,
      webSource: 'generate' as const,
    };
    const effective = effectiveEncryption(draft, bothSet);

    expect(effective).toMatchObject({
      web: true,
      webSource: 'own',
      webCertificate: '/etc/web.crt',
      webKey: '/etc/web.key',
    });
    expect(draft.web).toBe(false);
    expect(needsListener(effective)).toBe(true);
    expect(encryptionErrors(effective, true, true).web).toBe('');
  });

  it('turns web encryption off over a draft that had it on', () => {
    const draft = { ...NO_ENCRYPTION, web: true, made };

    expect(effectiveEncryption(draft, certOff).web).toBe(false);
  });

  it('shows one path as the file has it and raises no error', () => {
    const half = fileContract(lockedKey(CERT, '/etc/web.crt'));
    const effective = effectiveEncryption(NO_ENCRYPTION, half);

    expect(effective).toMatchObject({
      web: true,
      webCertificate: '/etc/web.crt',
      webKey: '',
    });
    expect(encryptionErrors(effective, true, true).web).toBe('');
  });

  it('returns the draft itself when the file sets no web key', () => {
    expect(effectiveEncryption(NO_ENCRYPTION, fileContract())).toBe(
      NO_ENCRYPTION,
    );
  });

  it('writes no web answer and gives printers a listener of their own', () => {
    const effective = effectiveEncryption(
      { ...NO_ENCRYPTION, printerHost: '192.168.1.50' },
      bothSet,
    );
    const decision = encryptionDecision(
      effective,
      ':8080',
      '8080',
      AUTOMATIC,
      false,
      true,
    );

    expect(decision.answers).not.toHaveProperty(CERT);
    expect(decision.answers).not.toHaveProperty(KEY);
    expect(decision.printers).toEqual({ addr: ':8443' });
    expect(decision.printerAddress).toBe('http://192.168.1.50:8443');
  });

  it('lets the person on from the step when the file sets the certificate and the draft has no paths', () => {
    const draft = new SetupDraft(null, null);
    draft.encrypt({
      web: true,
      webSource: 'own',
      webCertificate: '',
      webKey: '',
      printerHost: '192.168.1.50',
    });

    expect(stepIsComplete('encryption', draft, bothSet)).toBe(true);
  });
});
