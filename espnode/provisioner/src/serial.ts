export interface Reply {
  v: number;
  id: number;
  ok: boolean;
  error?: string;
  data?: Record<string, unknown>;
}

const errors: Record<string, string> = {
  invalid_settings:
    "Check the network name, passwords, broker and GPIO assignments.",
  locked: "Hold BOOT for three seconds after startup to edit settings.",
  no_stage: "Settings expired. Save again.",
  storage: "Storage failed. Read settings again before retrying.",
};

export class SerialLink {
  private port: SerialPort;
  private reader?: ReadableStreamDefaultReader<Uint8Array>;
  private loop?: Promise<void>;
  private pending?: {
    id: number;
    resolve: (r: Reply) => void;
    reject: (reason: Error) => void;
  };
  private next = 0;
  private closing = false;
  private lost: () => void;
  private log: (line: string) => void;

  constructor(port: SerialPort, lost: () => void, log: (line: string) => void) {
    this.port = port;
    this.lost = lost;
    this.log = log;
  }
  async open() {
    await this.port.open({
      baudRate: 115200,
      bufferSize: 8192,
      flowControl: "none",
    });
    if (!(await this.releaseResetLines()))
      this.log("Could not release DTR and RTS. The board may reset.");
    this.reader = this.port.readable!.getReader();
    this.loop = this.read(this.reader);
  }
  private async releaseResetLines() {
    // The UART bridge drives BOOT via DTR and EN via RTS. Request both
    // inactive together so diagnostics never issue a bootloader reset sequence.
    try {
      await this.port.setSignals({
        dataTerminalReady: false,
        requestToSend: false,
      });
      return true;
    } catch {
      // Some bridges lack modem controls. A cable pull can also reject this.
      return false;
    }
  }
  private line(raw: string) {
    if (!raw.startsWith("SW1<")) {
      // Never echo an outbound frame or an unknown board's arbitrary log text.
      if (/^SlopeWatch ESP32-S3 flash=\d+ psram=\d+ configured=[01]$/.test(raw))
        this.log(raw);
      return;
    }
    let r: Reply;
    try {
      r = JSON.parse(raw.slice(4));
    } catch {
      return;
    }
    if (
      !r ||
      r.v !== 1 ||
      !this.pending ||
      r.id !== this.pending.id ||
      typeof r.ok !== "boolean"
    )
      return;
    if (r.ok) this.pending.resolve(r);
    else
      this.pending.reject(
        Error(errors[r.error ?? ""] ?? "Device rejected the request."),
      );
  }
  private async read(reader: ReadableStreamDefaultReader<Uint8Array>) {
    let line = "",
      discard = false;
    const decoder = new TextDecoder();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        for (const c of decoder.decode(value, { stream: true })) {
          if (c === "\n") {
            if (!discard) this.line(line.replace(/\r$/, ""));
            line = "";
            discard = false;
          } else if (line.length >= 4096) discard = true;
          else if (!discard) line += c;
        }
      }
    } catch {
      /* A cable pull rejects the stream. */
    } finally {
      reader.releaseLock();
      this.pending?.reject(Error("USB disconnected."));
      if (!this.closing) this.lost();
    }
  }
  async command(
    op: string,
    fields: Record<string, unknown> = {},
    timeout = 2500,
  ) {
    if (this.pending || this.closing || !this.port.writable)
      throw Error("Serial port unavailable.");
    const id = ++this.next;
    const bytes = new TextEncoder().encode(
      "SW1>" + JSON.stringify({ ...fields, v: 1, id, op }) + "\n",
    );
    if (bytes.length > 2049)
      throw Error("Settings exceed the device frame size.");
    const writer = this.port.writable.getWriter();
    let timer: ReturnType<typeof setTimeout> | undefined;
    try {
      const result = await new Promise<Reply>((resolve, reject) => {
        this.pending = { id, resolve, reject };
        timer = setTimeout(
          () => reject(Error("No response. Check the port and press RESET.")),
          timeout,
        );
        writer
          .write(bytes)
          .catch(() => reject(Error("USB write failed. Reconnect the board.")));
      });
      // Only show scalar diagnostics. Never print config payloads, unknown text or writes.
      const summary =
        op === "status"
          ? Object.entries(result.data ?? {})
              .filter(
                ([key, v]) =>
                  [
                    "free_heap_bytes",
                    "age_ms",
                    "rssi",
                    "mqtt_connected",
                    "dht_success",
                    "rain_mv",
                    "soil_mv",
                  ].includes(key) &&
                  (typeof v === "number" || typeof v === "boolean"),
              )
              .map(([k, v]) => k + "=" + v)
              .join(" ")
          : "";
      this.log("← " + op + " #" + id + " OK " + summary);
      return result;
    } finally {
      clearTimeout(timer);
      this.pending = undefined;
      writer.releaseLock();
    }
  }
  async close() {
    this.closing = true;
    await this.reader?.cancel().catch(() => {});
    await this.loop;
    if (!this.port.readable && !this.port.writable) return false;
    const released = await this.releaseResetLines();
    await this.port.close();
    return released;
  }
}
