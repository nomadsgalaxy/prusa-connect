import type { SlotRegistry } from '@prusa/connect-ui/slots';

import type { AppContext } from '../src/lib/screens';

// What the counting screen records, read by the app's boundary tests.
export const screen: {
  mounts: number;
  failing: boolean;
  /** The registry the app hands its screens, from the last mount. */
  registry?: SlotRegistry | undefined;
  /** The context the app hands its screens, from the last mount. */
  ctx?: AppContext | undefined;
} = { mounts: 0, failing: false };
