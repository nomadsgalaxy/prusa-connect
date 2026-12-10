// The address a printer is told to dial, as the setup wizard asks it and the
// add-printer page writes it into prusa_printer_settings.ini.

import type { components } from '@prusa/connect';

const OWN = ['localhost', '127.0.0.1', '[::1]', '::1', '0.0.0.0', '::', '[::]'];

/**
 * Whether a host names only the machine that dials it: a loopback name, or
 * the unspecified address. On a printer that is the printer itself, so it is
 * never the address a printer is given.
 */
export const isOwnAddress = (host: string): boolean =>
  OWN.includes(host.trim().toLowerCase()) ||
  /^127\.\d+\.\d+\.\d+$/.test(host.trim());

/**
 * One address of the server: its kind, and the origin printers dial there
 * when the listener printers use answers at it. On an encrypted install that
 * listener has its own scheme and port, which the page's does not.
 */
export type ServerAddress = Pick<
  components['schemas']['PrinterAddressHost'],
  'address' | 'kind' | 'origin'
>;

/**
 * An address known only by its text, as the setup contract lists them: it is
 * taken for a network address with no listener of its own.
 */
export const networkAddress = (address: string): ServerAddress => ({
  address,
  kind: 'network',
});

export type AddressReason = 'saved' | 'page' | 'detected' | 'unreachable';

export interface AddressInput {
  /** The address stored for printers, when one is. */
  saved?: string | undefined;
  /** The URL the page is opened at. */
  page: URL;
  /** The server's own addresses, best first. */
  hosts: readonly ServerAddress[];
}

const IPV4 = /^\d{1,3}(\.\d{1,3}){3}$/;

/** Whether a host is a `.local` name, which a printer may not resolve. */
export const isLocalName = (host: string): boolean =>
  host.trim().toLowerCase().endsWith('.local');

const parse = (value: string | undefined): URL | undefined => {
  if (!value) return undefined;
  try {
    return new URL(value);
  } catch {
    return undefined;
  }
};

const withOrigin = (
  hosts: readonly ServerAddress[],
  predicate: (host: ServerAddress) => boolean,
): string | undefined =>
  hosts.find(
    (host) => IPV4.test(host.address) && host.origin && predicate(host),
  )?.origin;

/**
 * The address a printer is told to dial and why: the saved one; the page's
 * own host when it is a network address of the server, with the listener
 * printers use; the server's first network address in place of a loopback,
 * `.local`, tunnel or virtual page host, or in place of a network page host
 * the printers' listener is not bound to; and otherwise the page itself,
 * which a printer may not reach. A host the server does not list, such as a DNS
 * name or a reverse proxy, keeps the page's own scheme and port.
 */
export const printerTarget = (
  input: AddressInput,
): { origin: URL; reason: AddressReason } => {
  const saved = parse(input.saved);
  if (saved) return { origin: saved, reason: 'saved' };

  const { page } = input;
  const pageOrigin = new URL(page.origin);
  const host = page.hostname;

  if (!isOwnAddress(host) && !isLocalName(host)) {
    const row = input.hosts.find((candidate) => candidate.address === host);
    if (row === undefined) return { origin: pageOrigin, reason: 'page' };
    if (row.origin !== undefined && row.kind === 'network') {
      return { origin: new URL(row.origin), reason: 'page' };
    }

    const lan = withOrigin(input.hosts, (one) => one.kind === 'network');
    if (lan !== undefined) return { origin: new URL(lan), reason: 'detected' };
    return {
      origin: pageOrigin,
      reason: row.kind === 'network' ? 'page' : 'unreachable',
    };
  }

  const listener =
    withOrigin(input.hosts, (one) => one.kind === 'network') ??
    withOrigin(input.hosts, () => true);
  if (listener !== undefined) {
    return { origin: new URL(listener), reason: 'detected' };
  }

  const detected = input.hosts.find((candidate) =>
    IPV4.test(candidate.address),
  );
  if (detected) {
    const origin = new URL(page.origin);
    origin.hostname = detected.address;
    return { origin, reason: 'detected' };
  }

  return { origin: pageOrigin, reason: 'unreachable' };
};

/**
 * What to tell a person whose saved address is an IPv4 the server no longer
 * holds. `replace` is the host a button puts in its place, offered only when
 * the browser reached the server at a network address the server holds. `check` is
 * an address to look at, for a loopback page where nothing is known better.
 */
export const staleAddress = (
  input: AddressInput,
): { replace?: string; check?: string } | undefined => {
  const saved = parse(input.saved);
  if (!saved || !IPV4.test(saved.hostname)) return undefined;
  if (input.hosts.some((one) => one.address === saved.hostname)) {
    return undefined;
  }

  const host = input.page.hostname;
  const row = input.hosts.find((one) => one.address === host);
  if (row !== undefined && IPV4.test(host) && row.kind === 'network') {
    return { replace: host };
  }

  const first = input.hosts[0];
  if (isOwnAddress(host) && first !== undefined) {
    return { check: first.address };
  }

  return undefined;
};

/** Whether two addresses name the same origin, whatever their spelling. */
export const sameAddress = (a: string, b: string): boolean => {
  const first = parse(a);
  const second = parse(b);

  return first && second ? first.origin === second.origin : a === b;
};

/**
 * The origin of an address with its host replaced: the scheme and port stay,
 * so an address the server holds is stored with the way printers reach it.
 * The host is an IPv4 address, so it needs no brackets.
 */
export const addressAtHost = (origin: string, host: string): string => {
  const url = parse(origin);
  if (!url) return origin;

  url.hostname = host;

  return url.origin;
};

/**
 * The value to store for a candidate address: empty when it is the automatic
 * one, so the address keeps following the server.
 */
export const settledAddress = (candidate: string, automatic: string): string =>
  sameAddress(candidate, automatic) ? '' : candidate;

export type AddressProblem = 'origin' | 'own' | 'long';

/** A printer keeps this many bytes of a hostname. */
export const MAX_HOST_BYTES = 20;

/**
 * Whether a printer would cut a host name short. Only names ending in
 * prusa3d.com are shortened by the firmware and may be longer.
 */
export const hostTooLong = (host: string): boolean =>
  host.length > MAX_HOST_BYTES && !host.endsWith('prusa3d.com');

/**
 * What the server would refuse in an address stored for printers, so a person
 * is told before the request: not a bare http or https origin, a host that is
 * the machine itself, a port of zero, or a host a printer would cut short. Empty is fine, it
 * makes the address follow the server.
 */
export const printerAddressProblem = (
  address: string,
): AddressProblem | undefined => {
  if (address === '') return undefined;

  const url = parse(address);
  if (
    url === undefined ||
    (url.protocol !== 'http:' && url.protocol !== 'https:') ||
    url.username !== '' ||
    url.password !== '' ||
    url.pathname !== '/' ||
    address.includes('?') ||
    address.includes('#')
  ) {
    return 'origin';
  }

  // The URL parser refuses a port above 65535 but reads zero as a port.
  if (url.port === '0') return 'origin';

  if (isOwnAddress(url.hostname)) return 'own';
  if (hostTooLong(url.hostname)) return 'long';

  return undefined;
};
