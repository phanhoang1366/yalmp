export type Kind = "factory" | "app";
interface Image {
  path: string;
  size: number;
  offset: number;
  sha256: string;
}
export interface Release {
  target: "esp32s3";
  version: string;
  built: string;
  commit: string;
  protocol: 1;
  layout: string;
  flash: number;
  capacity: number;
  images: Record<Kind | "partition-table" | "bootloader", Image>;
}

function requireValid(ok: unknown, message: string): asserts ok {
  if (!ok) throw Error(message);
}

export function manifest(input: unknown): Release {
  const m = input as Release;
  const invalid =
    "This manifest is incompatible. Reload or select a matching SlopeWatch release.";
  requireValid(
    m?.target === "esp32s3" &&
      m.protocol === 1 &&
      m.flash === 16777216 &&
      typeof m.version === "string" &&
      m.version &&
      Number.isFinite(Date.parse(m.built)) &&
      /^[a-f0-9]{40}$/.test(m.commit) &&
      m.images,
    invalid,
  );
  for (const key of [
    "factory",
    "app",
    "partition-table",
    "bootloader",
  ] as const) {
    const f = m.images[key];
    requireValid(
      f?.path === m.commit + "/" + key + ".bin" &&
        /^[0-9a-f]{64}$/.test(f.sha256) &&
        Number.isSafeInteger(f.size) &&
        f.size > 0 &&
        Number.isSafeInteger(f.offset) &&
        f.offset >= 0 &&
        f.offset % 4096 === 0 &&
        f.offset + f.size <= m.flash,
      invalid,
    );
  }
  const { app, factory, bootloader, "partition-table": table } = m.images;
  requireValid(
    factory.offset === 0 &&
      bootloader.offset === factory.offset &&
      bootloader.size <= table.offset &&
      table.size <= 4096 &&
      table.size % 32 === 0 &&
      table.offset + table.size <= app.offset &&
      table.sha256 === m.layout &&
      app.offset % 65536 === 0 &&
      app.offset + app.size === factory.size &&
      Number.isSafeInteger(m.capacity) &&
      app.size <= m.capacity &&
      app.offset + m.capacity <= m.flash,
    invalid,
  );
  return m;
}

export async function digest(bytes: Uint8Array) {
  const hash = await crypto.subtle.digest("SHA-256", new Uint8Array(bytes));
  return Array.from(new Uint8Array(hash), (n) =>
    n.toString(16).padStart(2, "0"),
  ).join("");
}

export function checkTarget(chip: string, flash?: string) {
  requireValid(chip === "ESP32-S3", "Wrong chip. Select the ESP32-S3 board.");
  requireValid(
    flash === "16MB",
    "Could not confirm 16 MB flash. Check the board model and cable.",
  );
}

export async function checkTable(m: Release, table: Uint8Array) {
  const error =
    "Cannot verify the installed partition layout. Application update is unavailable.";
  requireValid(
    table.length === m.images["partition-table"].size &&
      (await digest(table)) === m.layout,
    error,
  );
  const view = new DataView(table.buffer, table.byteOffset, table.length);
  let apps = 0,
    nvs = false;
  for (
    let p = 0;
    p + 32 <= table.length && view.getUint16(p, true) === 0x50aa;
    p += 32
  ) {
    const type = table[p + 2],
      subtype = table[p + 3];
    const offset = view.getUint32(p + 4, true),
      size = view.getUint32(p + 8, true);
    if (type === 0) {
      apps++;
      requireValid(
        subtype === 0 &&
          offset === m.images.app.offset &&
          size === m.capacity &&
          size >= m.images.app.size,
        error,
      );
    } else {
      requireValid(
        offset + size <= m.images.app.offset ||
          offset >= m.images.app.offset + m.capacity,
        error,
      );
      if (type === 1 && subtype === 2 && size > 0) nvs = true;
    }
  }
  requireValid(apps === 1 && nvs, error);
}

export async function verify(m: Release, kind: Kind, bytes: Uint8Array) {
  const image = m.images[kind];
  const error =
    "Image does not match this ESP32-S3 release. Reload or check the selected files.";
  requireValid(
    bytes.length === image.size && (await digest(bytes)) === image.sha256,
    error,
  );
  const header = (offset: number) =>
    bytes[offset] === 0xe9 &&
    bytes[offset + 12] === 9 &&
    bytes[offset + 13] === 0;
  requireValid(header(0), error);
  if (kind === "factory") {
    const table = m.images["partition-table"];
    await checkTable(m, bytes.slice(table.offset, table.offset + table.size));
    requireValid(
      header(m.images.app.offset) &&
        (await digest(bytes.slice(m.images.app.offset))) ===
          m.images.app.sha256,
      error,
    );
  }
}

export async function fetchFile(path: string) {
  const response = await fetch("./firmware/" + path, {
    cache: "no-store",
    redirect: "error",
    mode: "same-origin",
    credentials: "omit",
    signal: AbortSignal.timeout(path === "manifest.json" ? 8000 : 60000),
  });
  if (!response.ok)
    throw Error("Release unavailable. Reload or select local firmware.");
  return response;
}
