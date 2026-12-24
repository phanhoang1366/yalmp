import test from "node:test";
import { Flasher } from "../src/flash.ts";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import {
  manifest,
  checkTable,
  checkTarget,
  verify,
  digest,
} from "../src/firmware.ts";

const root = process.env.FIRMWARE_DIR;
const commit = "1".repeat(40);
const image = (name: string, offset: number, size: number) => ({
  offset,
  size,
  sha256: "a".repeat(64),
  path: commit + "/" + name + ".bin",
});
const table = new Uint8Array(96);
const view = new DataView(table.buffer);
for (const [p, type, sub, offset, size] of [
  [0, 1, 2, 36864, 24576],
  [32, 0, 0, 65536, 4194304],
]) {
  view.setUint16(p, 0x50aa, true);
  table[p + 2] = type;
  table[p + 3] = sub;
  view.setUint32(p + 4, offset, true);
  view.setUint32(p + 8, size, true);
}
const hash = await digest(table);
const release = manifest({
  target: "esp32s3",
  version: "1",
  built: "2026-01-01",
  protocol: 1,
  commit,
  flash: 16777216,
  layout: hash,
  capacity: 4194304,
  images: {
    factory: image("factory", 0, 65600),
    app: image("app", 65536, 64),
    bootloader: image("bootloader", 0, 22000),
    "partition-table": { ...image("partition-table", 32768, 96), sha256: hash },
  },
});

test("reject incompatible targets, unbounded images and cross-origin paths", () => {
  assert.throws(() => checkTarget("ESP32", "16MB"));
  assert.throws(() => checkTarget("ESP32-S3", "8MB"));
  assert.throws(() => manifest({ ...release, protocol: 2 }));
  assert.throws(() => manifest({ ...release, target: "esp32" }));
  assert.throws(() => manifest({ ...release, capacity: 32 }));
  const broken = structuredClone(release);
  broken.images.app.path = "https://example.invalid/app.bin";
  assert.throws(() => manifest(broken));
});
test("installed layout, app offset and capacity must all match", async () => {
  await checkTable(release, table);
  await assert.rejects(checkTable(release, table.slice(0, 32)));
  await assert.rejects(checkTable({ ...release, capacity: 1024 }, table));
  const different = structuredClone(release);
  different.images.app.offset *= 2;
  await assert.rejects(checkTable(different, table));
  const changed = table.slice();
  changed[5]++;
  await assert.rejects(checkTable(release, changed));
});
test("check image header and integrity before writing", async () => {
  const data = new Uint8Array(64);
  data[0] = 0xe9;
  data[12] = 9;
  const m = structuredClone(release);
  m.images.app.sha256 = await digest(data);
  await verify(m, "app", data);
  data[12] = 0;
  await assert.rejects(verify(m, "app", data));
  m.images.app.sha256 = await digest(data);
  await assert.rejects(verify(m, "app", data));
});
test("an app update rechecks the board before writing and never falls back to factory", async () => {
  const data = new Uint8Array(64);
  data[0] = 0xe9;
  data[12] = 9;
  const m = structuredClone(release);
  m.images.app.sha256 = await digest(data);
  const flasher = new Flasher({ getInfo: () => ({}) } as SerialPort);
  let actual = table,
    reads = 0,
    writes = 0;
  const loader = {
    chip: { CHIP_NAME: "ESP32-S3" },
    async main() {},
    async detectFlashSize() {
      return "16MB";
    },
    async readFlash(offset: number, size: number) {
      reads++;
      assert.equal(offset, m.images["partition-table"].offset);
      assert.equal(size, table.length);
      return actual;
    },
    async writeFlash(options: { eraseAll: boolean; fileArray: unknown[] }) {
      writes++;
      assert.equal(options.eraseAll, false);
      assert.deepEqual(options.fileArray, [
        { address: m.images.app.offset, data },
      ]);
    },
  };
  Object.assign(flasher, { loader });
  assert(await flasher.open(m));
  assert.equal(reads, 1);
  actual = new Uint8Array(table.length);
  await assert.rejects(flasher.write(m, "app", data, () => {}));
  assert.equal(writes, 0);
  actual = table;
  await flasher.write(m, "app", data, () => {});
  assert.equal(reads, 3);
  assert.equal(writes, 1);
});
test(
  "built IDF images match the exact release distributed with the UI",
  { skip: !root },
  async () => {
    const m = manifest(
      JSON.parse(await readFile(join(root!, "manifest.json"), "utf8")),
    );
    for (const kind of ["app", "factory"] as const)
      await verify(m, kind, await readFile(join(root!, m.images[kind].path)));
    await checkTable(
      m,
      await readFile(join(root!, m.images["partition-table"].path)),
    );
  },
);
