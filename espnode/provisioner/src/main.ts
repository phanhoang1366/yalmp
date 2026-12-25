import { SerialLink } from "./serial.ts";
import { manifest, fetchFile, type Kind, type Release } from "./firmware.ts";
import type { Flasher } from "./flash.ts";

const el = <T extends HTMLElement = HTMLElement>(id: string) =>
  document.getElementById(id) as T;
const button = (id: string) => el<HTMLButtonElement>(id);
const form = el<HTMLFormElement>("settings");
const field = (name: string) =>
  form.elements.namedItem(name) as HTMLInputElement;
const files = el<HTMLInputElement>("files");
const progress = el<HTMLProgressElement>("progress");
const supported = window.isSecureContext && "serial" in navigator;
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
type Data = Record<string, unknown>;
let port: SerialPort | undefined,
  link: SerialLink | undefined,
  flasher: Flasher | undefined;
let release: Release | undefined, local: File | undefined;
let busy = false,
  polling: Promise<void> | undefined,
  responding = false,
  editable = false,
  paused = false,
  compatible = false;
let saved: Data = {};

function message(text: string, error = false) {
  el("message").textContent = text;
  el("message").classList.toggle("error", error);
  if (error && el("message").getBoundingClientRect().bottom < 0)
    el("message").scrollIntoView();
}
function list(id: string, entries: Data) {
  const dl = el(id);
  dl.replaceChildren();
  for (const [label, value] of Object.entries(entries)) {
    const dt = document.createElement("dt"),
      dd = document.createElement("dd");
    dt.textContent = label;
    dd.textContent = String(value ?? "—");
    dl.append(dt, dd);
  }
}
function log(line: string) {
  if (paused) return;
  const output = el("monitor");
  output.textContent = (
    output.textContent +
    "\n" +
    new Date().toLocaleTimeString() +
    " " +
    line
  )
    .split("\n")
    .slice(-100)
    .join("\n");
  output.scrollTop = output.scrollHeight;
}
function render() {
  button("connect").textContent = port ? "Disconnect" : "Connect USB";
  button("connect").disabled = !supported || busy;
  button("check").hidden = !!flasher;
  button("check").disabled = busy || !port || !release;
  button("cancel").hidden = !flasher;
  button("factory").hidden =
    !flasher || (!!local && local.name !== "factory.bin");
  button("update").hidden =
    !flasher || !compatible || (!!local && local.name !== "app.bin");
  button("retry").hidden = !link || responding;
  if (!port && !busy) button("connect").classList.add("primary");
  else if (port) button("connect").classList.remove("primary");
  for (const id of ["retry", "cancel", "factory", "update", "hosted"])
    button(id).disabled = busy || (id === "hosted" && !!flasher);
  files.disabled = busy || !!flasher;
  el("layout").hidden = !flasher;
  el("workspace").hidden = !responding;
  const diagnostics = el("diagnostics");
  const destination = editable
    ? el("firmware").parentElement!
    : el("workspace");
  if (diagnostics.parentElement !== destination) {
    if (editable) el("firmware").before(diagnostics);
    else destination.prepend(diagnostics);
  }
  el("mode").hidden = !flasher;
  el("mode").textContent = flasher ? "ESP32-S3 · Bootloader" : "";
  el("hint").hidden = !!flasher || responding;
  form.hidden = !editable;
  el<HTMLFieldSetElement>("fields").disabled = busy || !editable;
  el("lock").textContent = editable
    ? "Blank passwords keep the saved values for unchanged connections."
    : "To edit settings, hold BOOT for three seconds, then release it.";
}
function clearDevice() {
  responding = editable = compatible = false;
  saved = {};
  form.reset();
  list("device", {});
  el("monitor").textContent = "";
  el("hint").hidden = false;
}
async function closeDevice() {
  const previous = link,
    boot = flasher;
  link = flasher = undefined;
  clearDevice();
  const released = previous ? await previous.close() : true;
  if (boot) await boot.close();
  return released;
}
async function run(action: () => Promise<void>) {
  if (busy) return;
  busy = true;
  // Capture form data in the submit handler before disabling inputs.
  render();
  try {
    if (polling) await polling;
    await action();
  } catch (error) {
    if (error instanceof DOMException && error.name === "NotFoundError")
      message("No port selected.");
    else
      message(
        error instanceof Error
          ? error.message
          : "Reconnect the board and try again.",
        true,
      );
  } finally {
    busy = false;
    render();
  }
}
for (const [name, label] of [
  ["dht", "DHT11"],
  ["rain", "Rain (MH-RD)"],
  ["soil", "Soil moisture"],
]) {
  const row = document.createElement("div");
  row.className = "row";
  row.innerHTML =
    '<label><input type="checkbox" name="' +
    name +
    '">' +
    label +
    '</label><label>GPIO<select aria-label="' +
    label +
    ' GPIO" name="' +
    name +
    '_pin">' +
    [1, 2, 4, 5, 6, 7, 8, 9, 10]
      .map((n) => "<option>" + n + "</option>")
      .join("") +
    "</select></label>";
  el("pins").append(row);
}
async function readSettings() {
  saved = (await link!.command("get_config")).data!;
  form.reset();
  for (const [key, value] of Object.entries(saved)) {
    const input = field(key);
    if (!input) continue;
    if (input.type === "checkbox") input.checked = value === true;
    else input.value = String(value);
  }
  field("wifi_password").required = !saved.wifi_set;
  field("mqtt_password").required = !saved.mqtt_set;
  editable = true;
}
function showSample(data: Data) {
  const values = data.values as Data;
  const old = Number(data.age_ms) > Number(data.env_s) * 3000;
  const table = el<HTMLTableElement>("adc");
  const body = table.tBodies[0];
  body.replaceChildren();
  for (const sensor of ["rain", "soil"]) {
    const stats = data[sensor + "_adc"] as Data | undefined;
    const raw = values[sensor + "_raw"];
    if (old || data.age_ms == null || raw == null || stats?.median !== raw)
      continue;
    const counts = [stats.min, stats.median, stats.max, stats.spread];
    if (!counts.every(Number.isInteger)) continue;
    const row = body.insertRow();
    const label = document.createElement("th");
    label.scope = "row";
    label.textContent = sensor === "rain" ? "Rain" : "Soil";
    row.append(label);
    for (const count of counts) row.insertCell().textContent = String(count);
  }
  table.hidden = !body.rows.length;
  const reading = (key: string, unit: string, mv?: unknown) => {
    if (!(key in values)) return "Disabled";
    if (data.age_ms == null) return "Waiting";
    if (values[key] == null) return "Invalid";
    return (
      String(values[key]) +
      unit +
      (mv == null ? "" : " · " + mv + " mV") +
      (old ? " (stale)" : "")
    );
  };
  el("sample").textContent =
    data.age_ms == null
      ? "Waiting for first sample"
      : "Sample age " + (Number(data.age_ms) / 1000).toFixed(1) + " s";
  list("readings", {
    Temperature: reading("temperature_c", " °C"),
    Humidity: reading("humidity_percent", " %"),
    "Rain ADC": reading("rain_raw", "", data.rain_mv),
    "Soil ADC": reading("soil_raw", "", data.soil_mv),
    "Wi-Fi": data.wifi_connected
      ? data.rssi == null
        ? "Connected"
        : data.rssi + " dBm"
      : "Disconnected",
    Clock: data.clock_synced ? "Synchronized" : "Waiting for time",
    MQTT: data.mqtt_connected ? "Connected" : "Disconnected",
    "Free heap": data.free_heap_bytes + " bytes",
  });
  list("counters", {
    "DHT reads / attempts": data.dht_success + " / " + data.dht_attempts,
    "Checksum / timeout / format errors":
      data.dht_checksum +
      " / " +
      data.dht_timeouts +
      " / " +
      data.dht_malformed,
    "Rain / soil errors": data.rain_errors + " / " + data.soil_errors,
    "Wi-Fi disconnects / last reason":
      data.wifi_disconnects + " / " + data.wifi_last_reason,
    "MQTT submitted / acknowledged":
      data.mqtt_submitted + " / " + data.mqtt_acknowledged,
    "Pending / expired / dropped":
      data.mqtt_pending +
      " / " +
      data.mqtt_expired +
      " / " +
      data.mqtt_capacity_drops,
    "Reconnects / failures": data.mqtt_reconnects + " / " + data.mqtt_failures,
  });
}
async function refresh() {
  const data = (await link!.command("status")).data!;
  showSample(data);
  if (data.provisioning && !editable) await readSettings();
  if (!data.provisioning && editable) {
    form.reset();
    saved = {};
    editable = false;
  }
  render();
}
setInterval(() => {
  if (!busy && !polling && responding) {
    polling = refresh()
      .catch(() => {
        clearDevice();
        message(
          "Device stopped responding. Check USB and read the device again.",
          true,
        );
        render();
      })
      .finally(() => {
        polling = undefined;
      });
  }
}, 1500);

async function identify() {
  message("Reading device…");
  let info: Data | undefined;
  for (let n = 0; n < 3 && link; n++) {
    try {
      info = (await link.command("hello", {}, 850)).data;
      break;
    } catch {
      /* board may be booting */
    }
  }
  if (!link) return;
  if (info?.chip !== "ESP32-S3") {
    message(
      "No SlopeWatch response. For a new board, check the board for installation. Otherwise tap RESET and read it again.",
    );
    return;
  }
  el("hint").hidden = true;
  list("device", {
    Chip: info.chip,
    "Device ID": info.device_id,
    "Node ID": info.node_id,
    Firmware: info.firmware,
    Flash: Number(info.flash) / 1048576 + " MB",
    PSRAM: Number(info.psram) / 1048576 + " MB",
    Configuration: info.configured ? "Saved" : "Unconfigured",
  });
  await refresh();
  responding = true;
  message("Connected to " + info.node_id + ".");
}
async function open() {
  const connection = new SerialLink(
    port!,
    () => {
      if (link !== connection) return;
      link = port = undefined;
      clearDevice();
      void connection.close().catch(() => {});
      message("Serial connection lost. Reconnect the board.", true);
      render();
    },
    log,
  );
  link = connection;
  try {
    await connection.open();
  } catch {
    link = port = undefined;
    throw Error(
      "Cannot open the port. Close other serial tools and reconnect.",
    );
  }
  await identify();
}
button("connect").onclick = () =>
  run(async () => {
    if (port) {
      port = undefined;
      if (await closeDevice()) message("USB serial port closed.");
      else
        message(
          "USB serial port closed. Could not release DTR and RTS. If readings stop, release BOOT and tap RESET.",
          true,
        );
      return;
    }
    port = await navigator.serial.requestPort();
    await open();
  });
button("retry").onclick = () => run(identify);
button("reload").onclick = () => run(readSettings);
button("pause").onclick = () => {
  paused = !paused;
  button("pause").textContent = paused ? "Resume" : "Pause";
};
button("clear").onclick = () => {
  el("monitor").textContent = "";
};

async function restart(op: string, args: Data) {
  await link!.command(op, args, 5000);
  message("Restarting device…");
  clearDevice();
  await sleep(2100);
  await identify();
}
form.onsubmit = (event) => {
  event.preventDefault();
  const config: Data = {};
  for (const input of Array.from(form.elements) as HTMLInputElement[]) {
    if (!input.name || (input.type === "password" && !input.value)) continue;
    config[input.name] =
      input.type === "checkbox"
        ? input.checked
        : input.type === "number" || input.tagName === "SELECT"
          ? Number(input.value)
          : input.value;
  }
  void run(async () => {
    if (new Set([config.dht_pin, config.rain_pin, config.soil_pin]).size !== 3)
      throw Error("Choose three different GPIO pins.");
    if (config.ssid !== saved.ssid && !config.wifi_password)
      throw Error("Enter the password for this Wi-Fi network.");
    if (
      ["host", "port", "username"].some((key) => saved[key] !== config[key]) &&
      !config.mqtt_password
    )
      throw Error("Enter the password for this broker account.");
    const { id } = await link!.command("set_config", { config });
    await restart("save", { stage: id });
  });
};
button("eraseSettings").onclick = () => {
  if (confirm("Erase the saved Wi-Fi, MQTT and sensor settings and reboot?"))
    void run(() => restart("factory_reset", { confirm: "ERASE" }));
};
button("reboot").onclick = () => run(() => restart("reboot", {}));

async function loadRelease(useLocal: boolean) {
  release = undefined;
  local = undefined;
  list("build", {});
  el("release").textContent = "Checking release…";
  try {
    const chosen = Array.from(files.files ?? []);
    const file = chosen.find((f) => f.name === "manifest.json");
    if (useLocal) {
      local = chosen.find((f) => ["app.bin", "factory.bin"].includes(f.name));
      if (
        !file ||
        !local ||
        chosen.length !== 2 ||
        local.size > 16777216 ||
        file.size > 16384
      )
        throw Error("Select manifest.json and one matching binary.");
    } else files.value = "";
    release = manifest(
      useLocal
        ? JSON.parse(await file!.text())
        : await (await fetchFile("manifest.json")).json(),
    );
    const m = release;
    el("release").textContent =
      (useLocal ? "Local" : "Available") + " · " + m.version + " · ESP32-S3";
    const size = (n: number) => (n / 1024).toFixed(1) + " KiB";
    list("build", {
      Built: new Date(m.built).toLocaleString(),
      Commit: /^0+$/.test(m.commit) ? "Local build" : m.commit.slice(0, 12),
      Application: size(m.images.app.size),
      Factory: size(m.images.factory.size),
    });
  } catch {
    el("release").textContent = useLocal
      ? "Select the matching manifest.json and one app.bin or factory.bin."
      : "Release unavailable. Reload or select local firmware.";
  }
  render();
}
files.onchange = () => run(() => loadRelease(true));
button("hosted").onclick = () => run(() => loadRelease(false));

async function returnToDevice() {
  await closeDevice();
  await sleep(1200);
  if (port) await open();
}
button("cancel").onclick = () => run(returnToDevice);
button("check").onclick = () =>
  run(async () => {
    const { Flasher } = await import("./flash.ts");
    await closeDevice();
    message("Reading chip and partition table…");
    flasher = new Flasher(port!);
    try {
      compatible = await flasher.open(release!);
      el("layout").textContent = compatible
        ? "Application update keeps saved settings. Factory installation erases them."
        : "Cannot verify a compatible partition table. Application update is unavailable.";
      message("ESP32-S3 · 16 MB flash · Bootloader connected.");
    } catch (error) {
      await closeDevice().catch(() => {});
      port = undefined;
      if (error instanceof Error && /Wrong chip|16 MB/.test(error.message))
        throw error;
      throw Error(
        "Bootloader unavailable. Follow BOOT and RESET help, then reconnect.",
      );
    }
  });
async function install(kind: Kind) {
  if (
    kind === "factory" &&
    !confirm(
      "Factory installation overwrites the firmware and erases all saved settings. Continue?",
    )
  )
    return;
  progress.hidden = false;
  progress.removeAttribute("value");
  try {
    const m = release!;
    message("Checking firmware integrity…");
    const buffer = local
      ? await local.arrayBuffer()
      : await (await fetchFile(m.images[kind].path)).arrayBuffer();
    await flasher!.write(m, kind, new Uint8Array(buffer), (percent) => {
      progress.value = percent;
      message("Writing firmware · " + percent + "%. Keep USB connected.");
    });
    message("Firmware written. Restarting…");
    await returnToDevice();
  } catch (error) {
    await closeDevice().catch(() => {});
    port = undefined;
    const detail =
      error instanceof Error &&
      /Image does not|partition layout|Wrong chip|16 MB/.test(error.message)
        ? error.message
        : "Installation interrupted. Check the cable and release files.";
    throw Error(detail + " Reconnect to retry.");
  } finally {
    progress.hidden = true;
  }
}
button("update").onclick = () => run(() => install("app"));
button("factory").onclick = () => run(() => install("factory"));
if (supported) {
  message("Select the board’s USB serial port.");
  navigator.serial.addEventListener("disconnect", (event) => {
    if (event.target === port) {
      port = undefined;
      void closeDevice().catch(() => {});
      message("USB disconnected. Reconnect the board.", true);
      render();
    }
  });
} else
  message(
    "Open this page over HTTPS in desktop Chrome or Edge with Web Serial enabled.",
    true,
  );
void run(() => loadRelease(false));
