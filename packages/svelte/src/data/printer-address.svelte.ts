// The address printers dial, for the add-printer page and the network
// settings. The address is the server's, and a change is shown once applied.
import { type DataFault, faultOf } from './fault';
import {
  type PrinterAddressClient,
  type PrinterAddressState,
  readPrinterAddress,
  writePrinterAddress,
} from './services/printer-address';

/** A shared store, so a class (svelte-5.md). */
export class PrinterAddressStore {
  readonly #client: PrinterAddressClient;

  #state = $state.raw<PrinterAddressState | undefined>(undefined);
  #saving = $state(false);
  #error = $state<DataFault | undefined>(undefined);
  #flight: Promise<void> | undefined;
  // Counts the resets, so an answer to a request sent before one records
  // nothing.
  #resets = 0;
  // Counts the writes, so a read sent before one cannot draw the address back.
  #writes = 0;

  constructor(client: PrinterAddressClient) {
    this.#client = client;
  }

  /** The address and its source, undefined until the first answer. */
  get state(): PrinterAddressState | undefined {
    return this.#state;
  }

  /** True once a read has answered. */
  get loaded(): boolean {
    return this.#state !== undefined;
  }

  /** True while a change is on its way to the server. */
  get saving(): boolean {
    return this.#saving;
  }

  get error(): DataFault | undefined {
    return this.#error;
  }

  /** A second call while one read is in flight is given that read. */
  load(): Promise<void> {
    if (this.#flight) return this.#flight;

    const flight = this.#read().finally(() => {
      if (this.#flight === flight) this.#flight = undefined;
    });
    this.#flight = flight;

    return flight;
  }

  /** Forgets the address, when the person signed in changes. */
  reset(): void {
    this.#resets += 1;
    this.#flight = undefined;
    this.#state = undefined;
    this.#saving = false;
    this.#error = undefined;
  }

  /**
   * Stores the address, or an empty one to follow the server. True when the
   * server stored it. A change asked for while another is on its way is
   * dropped, and a refusal keeps what the server holds.
   */
  async set(address: string): Promise<boolean> {
    if (this.#saving) return false;

    const resets = this.#resets;
    this.#writes += 1;
    this.#saving = true;
    this.#error = undefined;
    try {
      const answer = await writePrinterAddress(this.#client, address);
      if (resets === this.#resets) this.#state = answer;

      return true;
    } catch (thrown) {
      if (resets === this.#resets) this.#error = faultOf(thrown);

      return false;
    } finally {
      if (resets === this.#resets) this.#saving = false;
    }
  }

  async #read(): Promise<void> {
    const resets = this.#resets;
    const writes = this.#writes;
    try {
      const answer = await readPrinterAddress(this.#client);
      if (resets !== this.#resets || writes !== this.#writes) return;
      this.#state = answer;
      this.#error = undefined;
    } catch (thrown) {
      if (resets === this.#resets) this.#error = faultOf(thrown);
    }
  }
}
