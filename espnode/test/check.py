"""Build the production codecs against the SDK's exact cJSON revision."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

base = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(base.parent / "common"))
import mqtt_subscriber as mqtt

cjson = Path(os.environ["IDF_PATH"]) / "components/json/cJSON"
with tempfile.TemporaryDirectory() as tmp:
    binary = Path(tmp) / "check.exe"
    subprocess.run(["gcc", "-std=gnu17", "-Wall", "-Wextra", "-Werror", "-Imain", f"-I{cjson}",
                    "test/host.c", "main/model.c", "main/config.c", "main/protocol.c",
                    "main/telemetry.c", str(cjson / "cJSON.c"), "-lm", "-o", str(binary)],
                   cwd=base, check=True)
    lines = subprocess.check_output([str(binary)]).splitlines()

env = "telemetry/environment"
routes = [env, "meta", "status", "status", "diagnostics", env, "meta"]
messages = [mqtt.decode(f"{mqtt.PREFIX}/bench-b/{suffix}", raw)
            for suffix, raw in zip(routes, lines, strict=True)]
expected = json.loads((mqtt.FIXTURES / "esp32_environment_analog.json").read_text())
assert messages[0] == expected, messages[0]
assert all(m["source"] == "esp32" for m in messages)
assert messages[1]["capabilities"]["surface_wetness"]
assert messages[2]["online"] and not messages[3]["online"]
assert messages[5]["data"] == {"temperature_c": None, "humidity_percent": None}
assert not messages[6]["capabilities"]["soil_moisture"]
assert [(m["sequence"], m["session_id"]) for m in messages if "sequence" in m] == [
    (i, expected["session_id"]) for i in (1, 2, 3)]
print("Host checks passed including seven MQTT packets and simulated configuration storage.")
