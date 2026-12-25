import test from "node:test";
import assert from "node:assert/strict";
import { SerialLink } from "../src/serial.ts";

function mock(supportsSignals = true) {
  let input: ReadableStreamDefaultController<Uint8Array>;
  const logs: string[] = [];
  let lost = false,
    closed = false;
  const requests: string[] = [];
  const events: unknown[] = [];
  const port = {
    readable: new ReadableStream<Uint8Array>({
      start(c) {
        input = c;
      },
    }),
    writable: new WritableStream<Uint8Array>({
      write(b) {
        requests.push(new TextDecoder().decode(b));
      },
    }),
    async open(options: SerialOptions) {
      events.push(["open", options.flowControl]);
    },
    async setSignals(signals: SerialOutputSignals) {
      events.push(["signals", signals, this.readable.locked]);
      if (!supportsSignals) throw Error("Unsupported");
    },
    async close() {
      assert(!this.readable.locked && !this.writable.locked);
      events.push(["close"]);
      closed = true;
    },
  };
  const link = new SerialLink(
    port as unknown as SerialPort,
    () => {
      lost = true;
    },
    (l) => logs.push(l),
  );
  return {
    link,
    logs,
    requests,
    events,
    send: (s: string) => input.enqueue(new TextEncoder().encode(s)),
    pull: () => input.error(Error()),
    lost: () => lost,
    closed: () => closed,
  };
}

test("diagnostics release BOOT and EN on open and before closing without a reset command", async () => {
  const p = mock();
  const idle = { dataTerminalReady: false, requestToSend: false };
  await p.link.open();
  assert.deepEqual(p.events, [
    ["open", "none"],
    ["signals", idle, false],
  ]);
  assert.equal(await p.link.close(), true);
  assert.deepEqual(p.events.slice(2), [["signals", idle, false], ["close"]]);
  assert.deepEqual(p.requests, []);
  assert(!p.lost());
});

test("unsupported modem controls still allow diagnostics and port cleanup", async () => {
  const p = mock(false);
  await p.link.open();
  const result = p.link.command("hello");
  p.send('SW1<{"id":1,"v":1,"ok":true}\n');
  assert((await result).ok);
  assert(p.logs.some((line) => line.includes("DTR")));
  assert.equal(await p.link.close(), false);
  assert(p.closed() && !p.lost());
});

test("match partial replies amid noise and oversized frames without echoing credentials", async () => {
  const p = mock();
  await p.link.open();
  const response = p.link.command("set_config", {
    config: { mqtt_password: "SECRET" },
  });
  await assert.rejects(p.link.command("status"));
  p.send(
    'logs SECRET\nSW1>{"SECRET":1}\nSW1<bad\n' +
      "x".repeat(5000) +
      '\nSW1<{"id":2,"v":1,"ok":true}\nSW',
  );
  p.send('1<{"v":1,"id":1,"ok":true}\r\n');
  assert.equal((await response).id, 1);
  assert.match(p.requests[0], /^SW1>.*SECRET.*\n$/);
  assert(!p.logs.join("").includes("SECRET"));
  await p.link.close();
  assert(p.closed() && !p.lost());
});
test("timeout, late reply and recovery", async () => {
  const p = mock();
  await p.link.open();
  await assert.rejects(p.link.command("hello", {}, 10), /No response/);
  const next = p.link.command("hello");
  p.send('SW1<{"id":1,"v":1,"ok":true}\nSW1<{"id":2,"v":1,"ok":true}\n');
  assert.equal((await next).id, 2);
  await p.link.close();
});
test("unplug rejects pending command and releases locks", async () => {
  const p = mock();
  await p.link.open();
  const result = p.link.command("status");
  p.pull();
  await assert.rejects(result, /USB/);
  assert(p.lost());
  await p.link.close();
  assert(p.closed());
});
