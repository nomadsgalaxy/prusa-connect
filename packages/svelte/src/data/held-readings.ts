// Heater readings held back so a store writes its rows once per window.
//
// A heater reading moves on nearly every frame of every printer, and a fleet
// runs to four hundred printers. A store that replaced its rows on each frame
// would rebuild every view of the fleet hundreds of times a second. So it
// holds the newest reading per path and writes all of them at once.
import type { Device } from '../domain/command';

/** One reading: the path in the printer's state tree, and what it now reads. */
export interface Reading {
  readonly path: string;
  /** `null` is the core removing the node, which is not a reading of zero. */
  readonly value: number | string | boolean | readonly string[] | null;
}

type Held = ReadonlyMap<string, Reading['value']>;

/** The newest reading per path, by printer, until a store takes them. */
export class HeldReadings {
  #held = new Map<string, Map<string, Reading['value']>>();

  hold(deviceId: string, reading: Reading): void {
    let paths = this.#held.get(deviceId);
    if (paths === undefined) {
      paths = new Map();
      this.#held.set(deviceId, paths);
    }
    paths.set(reading.path, reading.value);
  }

  /** Answers every held reading and holds none after. */
  take(): ReadonlyMap<string, Held> {
    const held = this.#held;
    this.#held = new Map();

    return held;
  }
}

/** One row with the held readings applied, or the same row when none moved it. */
const withHeld = (row: Device, held: Held): Device => {
  const moved = [...held].filter(([path, value]) =>
    value === null ? path in row.state : row.state[path] !== value,
  );
  if (moved.length === 0) return row;

  const state = Object.fromEntries([
    ...Object.entries(row.state).filter(([path]) => held.get(path) !== null),
    ...moved.filter(([, value]) => value !== null),
  ]);

  return { ...row, state };
};

/**
 * The rows with the held readings applied. A row no reading moved keeps its
 * reference, and so do the rows when none moved, so a window that changed
 * nothing costs no recomputation.
 */
export const withHeldReadings = (
  rows: readonly Device[],
  held: ReadonlyMap<string, Held>,
): readonly Device[] => {
  let next: Device[] | undefined;
  rows.forEach((row, at) => {
    const paths = held.get(row.id);
    if (paths === undefined) return;

    const moved = withHeld(row, paths);
    if (moved === row) return;

    next ??= [...rows];
    next[at] = moved;
  });

  return next ?? rows;
};
