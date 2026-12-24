import { ESPLoader, Transport } from "esptool-js";
import {
  checkTarget,
  checkTable,
  verify,
  type Kind,
  type Release,
} from "./firmware.ts";

export class Flasher {
  private loader: ESPLoader;
  private transport: Transport;
  private ready = false;
  private compatible = false;
  constructor(port: SerialPort) {
    this.transport = new Transport(port);
    this.loader = new ESPLoader({
      transport: this.transport,
      baudrate: 460800,
      romBaudrate: 115200,
      terminal: { clean() {}, write() {}, writeLine() {} },
    });
  }
  private async inspect(m: Release) {
    const table = m.images["partition-table"];
    await checkTable(m, await this.loader.readFlash(table.offset, table.size));
  }
  async open(m: Release) {
    await this.loader.main();
    checkTarget(
      this.loader.chip.CHIP_NAME,
      await this.loader.detectFlashSize(),
    );
    this.ready = true;
    try {
      await this.inspect(m);
      this.compatible = true;
    } catch {
      this.compatible = false;
    }
    return this.compatible;
  }
  async write(
    m: Release,
    kind: Kind,
    bytes: Uint8Array,
    progress: (percent: number) => void,
  ) {
    if (!this.ready || (kind === "app" && !this.compatible))
      throw Error("Check the board before installing.");
    await verify(m, kind, bytes);
    checkTarget(
      this.loader.chip.CHIP_NAME,
      await this.loader.detectFlashSize(),
    );
    if (kind === "app") await this.inspect(m);
    await this.loader.writeFlash({
      fileArray: [{ data: bytes, address: m.images[kind].offset }],
      flashMode: "keep",
      flashFreq: "keep",
      flashSize: "keep",
      compress: true,
      eraseAll: false,
      reportProgress: (_, written, total) =>
        progress(Math.floor((100 * written) / total)),
    });
  }
  async close() {
    try {
      if (this.ready) await this.loader.after("hard_reset");
    } finally {
      await this.transport.disconnect();
    }
  }
}
