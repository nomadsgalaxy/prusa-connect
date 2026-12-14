import { ApiError, PrusaConnect } from '@prusa/connect';
import { describe, expect, it } from 'vitest';

import { apiOn, said } from './api';

describe('said', () => {
  it("reads the sentence of the module's own refusal", () => {
    const refused = new ApiError(422, '{"code":"REFUSED","message":"the camera refused it with code 102"}');

    expect(refused.message).toBe('HTTP 422');
    expect(said(refused)).toBe('the camera refused it with code 102');
  });

  it('leaves an error with no sentence of its own alone', () => {
    expect(said(new ApiError(502, 'Bad Gateway'))).toBeUndefined();
    expect(said(new Error('offline'))).toBeUndefined();
  });
});

describe('apiOn', () => {
  it('calls and names the camera under the namespace the module is installed under', async () => {
    const installed = 'com.example.fork.buddy3d-camera';
    const paths: string[] = [];
    const client = new PrusaConnect({
      auth: { kind: 'session' },
      retryDelay: 0,
      fetch: (input) => {
        const address = input instanceof Request ? input.url : String(input);
        paths.push(new URL(address, 'http://module.test').pathname);

        return Promise.resolve(
          new Response('{}', {
            status: 200,
            headers: { 'content-type': 'application/json' },
          }),
        );
      },
    });

    const api = apiOn({ client, namespace: installed });
    await api.routes.listCameras();

    expect(paths).toEqual([`/api/v1/modules/${installed}/cameras`]);
    expect(api.cameraType).toBe(`${installed}/buddy3d`);
  });
});
