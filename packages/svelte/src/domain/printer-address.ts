// The address a printer is told to dial, as the setup wizard asks it and the
// add-printer page writes it into prusa_printer_settings.ini.

const OWN = ['localhost', '127.0.0.1', '[::1]', '::1', '0.0.0.0', '::', '[::]'];

/**
 * Whether a host names only the machine that dials it: a loopback name, or
 * the unspecified address. On a printer that is the printer itself, so it is
 * never the address a printer is given.
 */
export const isOwnAddress = (host: string): boolean =>
  OWN.includes(host.trim().toLowerCase()) ||
  /^127\.\d+\.\d+\.\d+$/.test(host.trim());

export type AddressReason = 'saved' | 'page' | 'detected' | 'unreachable';

export interface AddressInput {
  /** The address stored for printers, when one is. */
  saved?: string | undefined;
  /** The URL the page is opened at. */
  page: URL;
  /** The server's own addresses, best first. */
  hosts: readonly string[];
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

/**
 * The address a printer is told to dial and why: the saved one, the page's own
 * host when a printer can reach it, the server's first IPv4 address in place
 * of a loopback or `.local` page, and otherwise the page itself, which a
 * printer may not reach.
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
    return { origin: pageOrigin, reason: 'page' };
  }

  const detected = input.hosts.find((candidate) => IPV4.test(candidate));
  if (detected) {
    const origin = new URL(page.origin);
    origin.hostname = detected;
    return { origin, reason: 'detected' };
  }

  return { origin: pageOrigin, reason: 'unreachable' };
};

/**
 * What to tell a person whose saved address is an IPv4 the server no longer
 * holds. `replace` is the host a button puts in its place, offered only when
 * the browser reached the server at an address the server holds. `check` is
 * an address to look at, for a loopback page where nothing is known better.
 */
export const staleAddress = (
  input: AddressInput,
): { replace?: string; check?: string } | undefined => {
  const saved = parse(input.saved);
  if (!saved || !IPV4.test(saved.hostname)) return undefined;
  if (input.hosts.includes(saved.hostname)) return undefined;

  const host = input.page.hostname;
  if (IPV4.test(host) && input.hosts.includes(host)) {
    return { replace: host };
  }

  const first = input.hosts[0];
  if (isOwnAddress(host) && first !== undefined) {
    return { check: first };
  }

  return undefined;
};

/**
 * The value to store for a candidate address: empty when it is the automatic
 * one, so the address keeps following the server.
 */
export const settledAddress = (
  candidate: string,
  automatic: string,
): string => {
  const a = parse(candidate);
  const b = parse(automatic);
  const same = a && b ? a.origin === b.origin : candidate === automatic;
  return same ? '' : candidate;
};
