import { describe, expect, it } from 'vitest';

import {
  addressAtHost,
  isLocalName,
  printerAddressProblem,
  printerTarget,
  sameAddress,
  settledAddress,
  staleAddress,
} from './printer-address';

const LAN = '192.168.1.50';
const page = (url: string): URL => new URL(url);

describe('printerTarget', () => {
  it('keeps a saved address over everything else', () => {
    const target = printerTarget({
      saved: 'http://10.0.0.9:8080',
      page: page('http://localhost:8080'),
      hosts: [LAN],
    });

    expect(target.reason).toBe('saved');
    expect(target.origin.href).toBe('http://10.0.0.9:8080/');
  });

  it('uses the host the page is opened at when a printer can reach it', () => {
    const target = printerTarget({
      page: page('https://connect.example.com'),
      hosts: [LAN],
    });

    expect(target.reason).toBe('page');
    expect(target.origin.href).toBe('https://connect.example.com/');
  });

  it('swaps a loopback page for the first IPv4 address, keeping scheme and port', () => {
    const target = printerTarget({
      page: page('https://localhost:8443'),
      hosts: ['fe80::1', LAN, '10.0.0.2'],
    });

    expect(target.reason).toBe('detected');
    expect(target.origin.href).toBe(`https://${LAN}:8443/`);
  });

  it('swaps a .local page the same way', () => {
    const target = printerTarget({
      page: page('http://t36.local:8080'),
      hosts: [LAN],
    });

    expect(target.reason).toBe('detected');
    expect(target.origin.href).toBe(`http://${LAN}:8080/`);
  });

  it('is unreachable when the server reports no address, as in a container', () => {
    const target = printerTarget({
      page: page('http://localhost:8080'),
      hosts: [],
    });

    expect(target.reason).toBe('unreachable');
  });
});

describe('staleAddress', () => {
  const base = { hosts: [LAN] };

  it('offers the page host in place of a saved IP the server no longer holds', () => {
    expect(
      staleAddress({
        ...base,
        saved: 'http://10.0.0.9:8080',
        page: page(`http://${LAN}:8080`),
      }),
    ).toEqual({ replace: LAN });
  });

  it('only names an address to check when the page is on loopback', () => {
    expect(
      staleAddress({
        ...base,
        saved: 'http://10.0.0.9:8080',
        page: page('http://localhost:8080'),
      }),
    ).toEqual({ check: LAN });
  });

  it('says nothing about a saved name, such as a DNS name or a proxy', () => {
    expect(
      staleAddress({
        ...base,
        saved: 'https://connect.example.com',
        page: page(`http://${LAN}:8080`),
      }),
    ).toBeUndefined();
  });

  it('says nothing when the saved IP is one of the server addresses', () => {
    expect(
      staleAddress({
        hosts: [LAN, '10.8.0.2'],
        saved: 'http://10.8.0.2:8080',
        page: page(`http://${LAN}:8080`),
      }),
    ).toBeUndefined();
  });

  it('says nothing when there is no saved address', () => {
    expect(
      staleAddress({ ...base, page: page(`http://${LAN}:8080`) }),
    ).toBeUndefined();
  });

  it('says nothing for a page host the server does not hold or a DNS name', () => {
    const saved = 'http://10.0.0.9:8080';

    expect(
      staleAddress({ ...base, saved, page: page('http://203.0.113.7:8080') }),
    ).toBeUndefined();
    expect(
      staleAddress({
        ...base,
        saved,
        page: page('http://connect.example.com'),
      }),
    ).toBeUndefined();
  });

  it('says nothing for a loopback page when the server reports no address, as in a container', () => {
    expect(
      staleAddress({
        hosts: [],
        saved: 'http://10.0.0.9:8080',
        page: page('http://localhost:8080'),
      }),
    ).toBeUndefined();
  });
});

describe('known limits', () => {
  it('a bridged container whose host changed its IP shows no note', () => {
    expect(
      staleAddress({
        hosts: [],
        saved: 'http://192.168.1.10:8080',
        page: page('http://192.168.1.20:8080'),
      }),
    ).toBeUndefined();
  });

  it('a server in a NAT virtual machine opened at localhost gets a note without a button', () => {
    const stale = staleAddress({
      hosts: ['172.22.16.1'],
      saved: 'http://192.168.1.10:8080',
      page: page('http://localhost:8080'),
    });

    expect(stale).toEqual({ check: '172.22.16.1' });
  });

  it('an unflagged, unnamed tunnel that ranks first is detected as the address', () => {
    const target = printerTarget({
      page: page('http://localhost:8080'),
      hosts: ['10.8.0.2', LAN],
    });

    expect(target.origin.hostname).toBe('10.8.0.2');
  });
});

describe('settledAddress', () => {
  it('is empty when the candidate is the automatic address', () => {
    expect(settledAddress(`http://${LAN}:8080`, `http://${LAN}:8080`)).toBe('');
    expect(settledAddress(`http://${LAN}:8080/`, `http://${LAN}:8080`)).toBe(
      '',
    );
  });

  it('keeps a candidate that differs', () => {
    expect(settledAddress(`http://${LAN}:9090`, `http://${LAN}:8080`)).toBe(
      `http://${LAN}:9090`,
    );
    expect(settledAddress('http://10.0.0.9:8080', `http://${LAN}:8080`)).toBe(
      'http://10.0.0.9:8080',
    );
  });
});

describe('sameAddress', () => {
  it('compares origins, not spellings', () => {
    expect(sameAddress(`http://${LAN}:8080/`, `http://${LAN}:8080`)).toBe(true);
    expect(sameAddress(`http://${LAN}`, `http://${LAN}:80`)).toBe(true);
    expect(sameAddress(`http://${LAN}:8080`, `https://${LAN}:8080`)).toBe(
      false,
    );
  });
});

describe('addressAtHost', () => {
  it('keeps the scheme and port and changes the host', () => {
    expect(addressAtHost('https://192.168.1.9:8443', '10.0.0.4')).toBe(
      'https://10.0.0.4:8443',
    );
    expect(addressAtHost('http://192.168.1.9:8080', '10.0.0.4')).toBe(
      'http://10.0.0.4:8080',
    );
  });
});

describe('isLocalName', () => {
  it('matches names that end in .local only', () => {
    expect(isLocalName('t36.local')).toBe(true);
    expect(isLocalName('T36.LOCAL')).toBe(true);
    expect(isLocalName('t36.localhost')).toBe(false);
    expect(isLocalName('local')).toBe(false);
    expect(isLocalName(LAN)).toBe(false);
  });
});

// The rows the server's own check refuses, in the same words, so a person is
// told in the browser what the server would answer.
describe('printerAddressProblem', () => {
  it('accepts an empty address, which makes the address follow the server', () => {
    expect(printerAddressProblem('')).toBeUndefined();
  });

  it('accepts a bare http or https origin', () => {
    expect(printerAddressProblem('http://192.168.1.50:8080')).toBeUndefined();
    expect(printerAddressProblem('https://print.example.net')).toBeUndefined();
    expect(printerAddressProblem('https://print.example.net/')).toBeUndefined();
  });

  it.each([
    ['a host with no scheme', '192.168.1.50:8080'],
    ['another scheme', 'ftp://192.168.1.50'],
    ['a path', 'http://192.168.1.50/printers'],
    ['a query', 'http://192.168.1.50?a=1'],
    ['a fragment', 'http://192.168.1.50#top'],
    ['credentials', 'http://user:secret@192.168.1.50'],
    ['text that is no address', 'not an address'],
  ])('refuses %s as not an origin', (_row, address) => {
    expect(printerAddressProblem(address)).toBe('origin');
  });

  it.each([
    ['localhost', 'http://localhost:8080'],
    ['a loopback address', 'http://127.0.0.1:8080'],
    ['the unspecified address', 'http://0.0.0.0:8080'],
    ['an IPv6 loopback', 'http://[::1]:8080'],
  ])(
    'refuses %s, which on a printer is the printer itself',
    (_row, address) => {
      expect(printerAddressProblem(address)).toBe('own');
    },
  );

  it('refuses a host a printer would cut short, except under prusa3d.com', () => {
    expect(printerAddressProblem('http://a-very-long-host-name.example')).toBe(
      'long',
    );
    expect(
      printerAddressProblem('http://a-very-long-host-name.prusa3d.com'),
    ).toBeUndefined();
    // The printer keeps twenty bytes.
    expect(printerAddressProblem(`http://${'a'.repeat(20)}`)).toBeUndefined();
    expect(printerAddressProblem(`http://${'a'.repeat(21)}`)).toBe('long');
  });
});
