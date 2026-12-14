import type { AddressReason } from '../../domain/printer-address';

/** The four steps of adding a printer, in order. */
export type AddPrinterStep = 'prepare' | 'printer' | 'waiting' | 'connected';

/**
 * How a new printer joins this server. `approval` waits for a person to
 * approve the code each printer shows; `automatic` approves every printer that
 * asks.
 */
export type PrinterAdmission = 'approval' | 'automatic';

/**
 * A printer that has asked to join and is waiting for a person to admit it.
 *
 * `code` and `fingerprint` are what the printer shows on its own display.
 * They are the pair an approval is checked against, because the name beside
 * them was chosen by whoever set the printer up and proves nothing.
 *
 * There is no field for when the printer asked. `Registration` in the core's
 * own schema carries the code, the fingerprint, the connector, the model, the
 * firmware and the serial, and no timestamp, so a row that showed one would be
 * showing a fact the server does not have.
 */
export interface PendingPrinter {
  code: string;
  fingerprint: string;
  /** What the printer is, as a person reads it, when it said. */
  model?: string | undefined;
  /**
   * The spelling the card draws the printer by: the model's own spelling in
   * the host's vocabulary, when the host knows the model.
   */
  icon?: string | undefined;
  /**
   * The model as the printer spells it, which the icon looks up in the
   * device-model vocabulary when it has no drawing of its own.
   */
  reported?: string | undefined;
  firmware?: string | undefined;
  serial?: string | undefined;
  /**
   * The printer this server already has this machine as, when it has one.
   * Approving the request takes away the access that printer has now, so the
   * card warns about it. `name` is absent for a printer this person may not
   * read.
   */
  replaces?: { deviceId: string; name?: string | undefined } | undefined;
}

/** A printer that was let in and has not dialled in yet. */
export interface JoiningPrinter {
  code: string;
  model?: string | undefined;
  icon?: string | undefined;
  serial?: string | undefined;
}

/** A printer that was let in and is now connected. */
export interface JoinedPrinter {
  deviceId: string;
  /** Its name in this server, which is the model and serial until renamed. */
  name: string;
  model?: string | undefined;
  icon?: string | undefined;
  /**
   * The model as the printer spells it, which the icon looks up in the
   * device-model vocabulary when it has no drawing of its own.
   */
  reported?: string | undefined;
  /** Its page. */
  href: string;
}

/** Why the server turned a printer away at the door. */
export type RefusedReason = 'unknown_credentials' | 'not_admitted';

/** A printer the server turned away while this screen waited. */
export interface RefusedPrinter {
  reason: RefusedReason;
  model?: string | undefined;
  firmware?: string | undefined;
}

/** Where a printer points itself, which is what the generated file carries. */
export interface AutoConnect {
  host: string;
  port: number;
  tls: boolean;
  /**
   * True where the printer must trust the connect.der on its USB stick: the
   * listener's certificate is signed by this deployment's own authority.
   */
  customCert?: boolean;
  wsUrl: string;
  registerUrl: string;
  /** Why the file names this host. */
  reason: AddressReason;
  /**
   * True when the server's configuration file names the address, so this
   * page cannot change it.
   */
  fixed?: boolean | undefined;
  /**
   * The stored address is one this server no longer holds. `replace` is the
   * host the browser reached the server at, which the server does hold, and
   * `check` is an address of the server's to look at when none is known
   * better.
   */
  stale?:
    { replace?: string | undefined; check?: string | undefined } | undefined;
}

/**
 * What the screen reads, and what it hands back. A callback says what the
 * reader did and never how to do it, so a product on another core hands in an
 * object of its own and decides for itself what an approval performs.
 */
export interface AddPrinterScreenProps {
  connection: AutoConnect;
  /**
   * How a new printer joins, as the server says. Undefined until it has
   * answered: the screen does not guess which steps to show.
   */
  admission: PrinterAdmission | undefined;
  /** Every printer waiting for a decision, whoever started it. */
  pending: readonly PendingPrinter[];
  /** The printers let in since the person began, not yet connected. */
  joining: readonly JoiningPrinter[];
  /**
   * The printers let in since the person began that have dialled in. A host
   * keeps one here once it has arrived, even if it drops again.
   */
  joined: readonly JoinedPrinter[];
  /** The last printer turned away since the person began. */
  refused: RefusedPrinter | undefined;
  /**
   * The certificate of this server's own authority, which a printer that
   * trusts it loads as connect.der. Undefined while it is read, null when the
   * server has none to give.
   */
  authority?: Blob | null | undefined;
  /** The documentation address, ending in a slash, for the certificates page. */
  docsHref?: string | undefined;
  /** Where the trail leads back to. */
  printersHref: string;
  /** The page that changes the address printers dial. Absent, no link. */
  addressHref?: string | undefined;
  /** True while a replacement address is on its way to the server. */
  addressSaving?: boolean | undefined;
  /** The last refusal of a replacement address, as it was thrown. */
  addressError?: unknown;
  /** The last refusal of a request, as it was thrown. */
  error?: unknown;
  /**
   * How long the waiting step waits before it opens the help, in
   * milliseconds. A printer that asks shows up within seconds.
   */
  helpAfterMs?: number | undefined;
  /** Which step opens. The screen holds the step from there on. */
  initialStep?: AddPrinterStep | undefined;
  /**
   * The person began to add a printer: the screen opened, or they chose to
   * add another one. The host counts approvals, arrivals and refusals from
   * this moment, so a printer added earlier is not shown as the one just
   * added. A printer that registers before the waiting step opens, as one on
   * a server that approves at once does, still counts.
   */
  onBegin: () => void;
  /** The person chose to store this host as the address printers dial. */
  onReplaceAddress: (host: string) => void;
  onApprove: (code: string) => void;
  onReject: (code: string) => void;
}
