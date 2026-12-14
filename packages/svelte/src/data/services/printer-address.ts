// The requests about the address printers dial. A service names the SDK
// operation and its parameters and keeps no state (svelte-data.md).
import type { PrusaConnect } from '@prusa/connect';

/** What the printer address store needs of the SDK, and no more. */
export type PrinterAddressClient = Pick<
  PrusaConnect,
  'getPrinterAddress' | 'setPrinterAddress'
>;

/**
 * The stored address, where it comes from, and this machine's addresses, as
 * `get-printer-address` answers them.
 */
export type PrinterAddressState = Awaited<
  ReturnType<PrusaConnect['getPrinterAddress']>
>;

/** The address as the running server holds it. */
export const readPrinterAddress = (
  client: PrinterAddressClient,
): Promise<PrinterAddressState> => client.getPrinterAddress();

/**
 * Stores the address printers dial. An empty address makes it follow the
 * server. The answer is the state as the server applied it.
 */
export const writePrinterAddress = (
  client: PrinterAddressClient,
  address: string,
): Promise<PrinterAddressState> =>
  client.setPrinterAddress({ body: { address } });
