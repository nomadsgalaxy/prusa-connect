import { describe, expect, it } from 'vitest';
import { describeFault } from '../i18n/fault';
import { faultOf, TOO_LARGE_FAULT } from './fault';

describe('faultOf', () => {
  it('reads a 413 with no code as a body a proxy found too large', () => {
    const refused = Object.assign(new Error('HTTP 413'), { status: 413 });

    const fault = faultOf(refused);

    expect(fault.code).toBe(TOO_LARGE_FAULT);
    expect(fault.status).toBe(413);
  });

  it('keeps the code of a 413 the core answered', () => {
    const refused = Object.assign(new Error('too large'), {
      code: 'core.validation/UPLOAD_TOO_LARGE',
      status: 413,
    });

    expect(faultOf(refused).code).toBe('core.validation/UPLOAD_TOO_LARGE');
  });

  it('describes a proxy refusal with the setting to raise', () => {
    const described = describeFault(
      faultOf(Object.assign(new Error('HTTP 413'), { status: 413 })),
    );

    expect(described.title).toMatch(/proxy/u);
    expect(described.action).toMatch(/client_max_body_size/u);
  });

  it('keeps the trace id the server stamped on a refusal', () => {
    const refusal = Object.assign(new Error('boom'), {
      code: 'core.x/Y',
      status: 500,
      traceId: 'abc123',
    });

    const fault = faultOf(refusal);

    expect(fault.traceId).toBe('abc123');
    expect(describeFault(fault).traceId).toBe('abc123');
  });

  it('has no trace id for a failure that never reached the server', () => {
    expect(faultOf(new Error('offline')).traceId).toBeUndefined();
  });
});
