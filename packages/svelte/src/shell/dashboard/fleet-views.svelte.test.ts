import type { StreamEvent } from '@prusa/connect';
import { describe, expect, it } from 'vitest';

import { createFleet, FLEET_HEATER_WINDOW_MS } from '../../data/fleet.svelte';
import { fakeClock } from '../../data/stubs';
import { fakeDevice, fakeFleetClient } from '../../test/fakes';
import { FleetViews } from './fleet-views.svelte';

const SAMPLED = 'com.prusa.connect.device.telemetry.sampled';

/** One reading off the state tree, as the core publishes it. */
const sampled = (
  deviceId: string,
  path: string,
  value: number | boolean | null,
): StreamEvent => ({
  type: SAMPLED,
  id: '1',
  payload: { path, value },
  envelope: {
    specversion: '1.0',
    id: '1',
    source: `urn:prusa:connect:printer/${deviceId}`,
    type: SAMPLED,
    time: '2026-12-07T00:00:00Z',
    subject: `device:${deviceId}`,
    hops: 0,
    evclass: 'telemetry',
  },
});

describe('FleetViews over a live fleet', () => {
  // A tool changer parks the head it put down, and a printer that docks a
  // head removes that head's nozzle reading.
  it('draws the nozzle of the head picked now, after a head change', async () => {
    const clock = fakeClock();
    const { client } = fakeFleetClient([
      {
        ...fakeDevice('xl'),
        state: {
          '/tools/0/active': true,
          '/tools/0/nozzle_temp': 215,
          '/tools/1/active': false,
          '/tools/1/nozzle_temp': 170,
        },
      },
    ]);
    const fleet = createFleet(client, undefined, clock);
    await fleet.load();
    const views = new FleetViews(fleet);
    expect(views.view('xl')?.nozzle).toBe(215);

    await fleet.apply(sampled('xl', '/tools/0/active', false));
    await fleet.apply(sampled('xl', '/tools/1/active', true));
    await fleet.apply(sampled('xl', '/tools/0/nozzle_temp', null));
    await fleet.apply(sampled('xl', '/tools/1/nozzle_temp', 214));
    clock.advance(FLEET_HEATER_WINDOW_MS);

    expect(views.view('xl')?.nozzle).toBe(214);
  });
});
