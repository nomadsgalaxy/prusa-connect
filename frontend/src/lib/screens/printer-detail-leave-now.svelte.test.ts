// Leaving what a printer page shows while a module's live view plays: the page
// tears the view down, and the view reads its camera while it goes.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';

import { Cameras } from '@prusa/connect-ui/data';
import { Router } from '@prusa/connect-ui/router';
import { SlotRegistry } from '@prusa/connect-ui/slots';

import { appContext } from '../../test/app-context';
import { FakeNavigation } from '../../test/navigation';
import { json, stubFetch } from '../../test/stub';
import { stopped } from '../../test/teardown-log';
import TeardownView from '../../test/teardown-view.svelte';
import WithSlots from '../../test/with-slots.svelte';
import { PATTERNS } from '../routes';
import PrinterDetail from './printer-detail.svelte';

const MODULE = 'cams';

const CAMERA = {
  name: 'bed-cam',
  type: `${MODULE}/cam`,
  device_id: 'a',
  formats: ['jpeg'],
  serving: true,
  snapshot: true,
  stream: false,
  watch: false,
};

const PRINTING = {
  id: 'a',
  name: 'Printer a',
  kind: 'printer',
  model: 'MK4S',
  connected: true,
  labels: {},
  actions: ['observe', 'operate'],
  capabilities: [],
  state: { '/state': 'PRINTING' },
  job: {
    display_name: 'a.gcode',
    id: '65d10bad-b890-4dc6-8fd2-c1cf626f8ea2',
    device_job_id: '14',
    path: 'usb/a.gcode',
    progress: 10,
    running: true,
    state: 'PRINTING',
    time_remaining_ms: 60000,
  },
  link: { counted: false },
};

const SECOND = { ...PRINTING, id: 'b', name: 'Printer b' };

// The Now tab of the first printer, with a module's live view playing.
const playing = async (): Promise<{ go: (path: string) => void }> => {
  const routes = {
    'GET /api/v1/devices': json(200, { items: [PRINTING, SECOND], total: 2 }),
    'GET /api/v1/camera-types': json(200, {
      items: [
        { type: 'generic' },
        { type: `${MODULE}/cam`, title: 'Cam', module: MODULE },
      ],
    }),
    'GET /api/v1/cameras': json(200, { items: [CAMERA] }),
  };
  vi.stubGlobal('fetch', stubFetch(routes).fetch);
  // The still loads, so the picture offers its live view.
  vi.stubGlobal(
    'Image',
    class {
      onload: (() => void) | null = null;
      set src(_: string) {
        queueMicrotask(() => this.onload?.());
      }
    },
  );
  const registry = new SlotRegistry();
  registry.declare(MODULE, { camera_view: [{ id: 'view', title: 'View' }] });
  registry.registerSection(MODULE, 'camera-view', 'view', TeardownView);

  // The real router, so a move writes the path the page reads its printer and
  // tab from.
  const router = new Router({
    known: PATTERNS,
    navigation: new FakeNavigation('/printers/a'),
  });
  const ctx = appContext(routes, {
    go: (path: string) => {
      router.path = path;
    },
  });
  Object.defineProperty(ctx, 'params', { get: () => router.params });

  await render(WithSlots, { props: { registry, screen: PrinterDetail, ctx } });
  await page.getByRole('button', { name: 'Play bed-cam live' }).click();
  await expect.element(page.getByText('live bed-cam')).toBeVisible();

  return {
    go: (path: string) => {
      router.path = path;
    },
  };
};

describe('leaving a printer page while a module live view plays', () => {
  const errors: string[] = [];
  const onError = (event: ErrorEvent): void => {
    errors.push(
      event.error instanceof Error
        ? (event.error.stack ?? event.error.message)
        : event.message,
    );
  };

  beforeEach(() => {
    window.addEventListener('error', onError);
  });

  afterEach(() => {
    window.removeEventListener('error', onError);
    errors.length = 0;
    stopped.length = 0;
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('opens the other tab and stops the view for its camera', async () => {
    const { go } = await playing();

    go('/printers/a/files');

    await expect
      .element(page.getByRole('tab', { name: 'Files' }))
      .toHaveAttribute('data-state', 'active');
    expect(errors).toEqual([]);
    expect(stopped).toEqual(['bed-cam']);
  });

  it('shows the other printer and stops the view for its camera', async () => {
    const { go } = await playing();

    go('/printers/b');

    await expect
      .element(page.getByRole('heading', { name: 'Printer b' }))
      .toBeVisible();
    expect(errors).toEqual([]);
    expect(stopped).toEqual(['bed-cam']);
  });

  it('stops the clock of the printer it left', async () => {
    const refresh = vi.spyOn(Cameras.prototype, 'refresh');
    const ticked = (): (string | undefined)[] =>
      (refresh.mock.contexts as Cameras[]).map((store) => store.deviceId);
    const { go } = await playing();

    go('/printers/b');
    await expect
      .element(page.getByRole('heading', { name: 'Printer b' }))
      .toBeVisible();
    refresh.mockClear();

    // Two ticks of b span more than one wait, so a clock of a still running
    // would have ticked as well.
    await expect
      .poll(() => ticked().filter((id) => id === 'b').length, { timeout: 7000 })
      .toBeGreaterThanOrEqual(2);
    expect(ticked()).not.toContain('a');
  });
});
