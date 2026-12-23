"""Exercise the shipped gateway outbox schema, offline CLI and startup boundary."""

import json
import sqlite3
import sys
import unittest
from contextlib import closing
from pathlib import Path
from threading import Event
from unittest.mock import patch
from uuid import uuid4

from landslided.__main__ import main, run
from landslided.config import StorageConfig, load_config
from landslided.outbox_upgrade import audit_outbox, require_current_outbox
from landslided.storage import Outbox, Outgoing


FIXTURES = Path(__file__).resolve().parents[2] / "common/fixtures/mqtt"
NODE = "duo-s-01"


def packet(name):
    return json.loads((FIXTURES / f"gateway_{name}.json").read_bytes())


class UpgradeTests(unittest.TestCase):
    def setUp(self):
        prefix = Path.cwd() / f".upgrade-test-{uuid4().hex}"
        self.path = prefix.with_suffix(".db")
        self.config = StorageConfig(enabled=True, path=str(self.path), min_free_mb=0)
        self.toml = prefix.with_suffix(".toml")
        self.addCleanup(self.toml.unlink, missing_ok=True)
        for suffix in ("", "-wal", "-shm", "-journal"):
            self.addCleanup(Path(str(self.path) + suffix).unlink, missing_ok=True)
        self.toml.write_text(
            f"[storage]\nenabled = true\npath = {json.dumps(str(self.path))}\n"
            '[mqtt]\nusername = "test"\npassword_env = "SLOPEWATCH_TEST_UNSET"\n', encoding="utf-8")
        mot = packet("motion_durable")
        env = dict(packet("environment"), record_id="d" * 32)
        del mot["source"], env["source"]
        mot["extension"] = "µ"
        records = []
        for i, (p, suffix) in enumerate(((mot, "motion"), (env, "environment"),
                                         (dict(env, source="gateway", record_id="e" * 32), "environment"))):
            raw = json.dumps(p, ensure_ascii=False).replace("0.155", "0.15500")
            records.append(Outgoing(p["record_id"], f"slopewatch/v1/nodes/{NODE}/telemetry/{suffix}",
                                    raw, 1000.5 + i, i == 0, i == 0))
        with closing(Outbox(self.config)) as outbox:
            self.assertEqual(outbox.append(records, {}), (3, 0, 0))
            outbox.db.execute("PRAGMA user_version=0")  # deployed schema

    def snapshot(self):
        with closing(sqlite3.connect(self.path)) as db:
            return (db.execute("PRAGMA user_version").fetchone()[0],
                    db.execute("SELECT * FROM outbox ORDER BY id").fetchall())

    def cli(self, action):
        with patch.object(sys, "argv", ["landslided", "--config", str(self.toml), action]), patch("logging.basicConfig"):
            return main()

    def test_read_only_before_migration_and_byte_stable_retry(self):
        before = self.snapshot()
        self.assertEqual(before[0], 0)
        with self.assertRaisesRegex(ValueError, "--migrate-outbox"):
            require_current_outbox(self.config)
        report = audit_outbox(self.config, NODE)
        self.assertEqual((report.records, report.legacy, report.past_retention), (3, 2, 1))
        self.assertEqual(before, self.snapshot())
        result = audit_outbox(self.config, NODE, migrate=True)
        self.assertEqual(result, report)
        require_current_outbox(self.config)
        version, rows = self.snapshot()
        self.assertEqual(version, 1)
        self.assertEqual(len(rows), 3)
        for old, new in zip(before[1], rows):
            self.assertEqual(old[:3] + old[4:8], new[:3] + new[4:8])
            self.assertEqual(new[8], len((new[2] + new[3]).encode("utf-8")))
            self.assertEqual(json.loads(new[3]), dict(json.loads(old[3]), source="gateway"))
            if old[0] < 3:
                self.assertEqual(new[3].replace('"source":"gateway",', "", 1), old[3])
            else:
                self.assertEqual(old, new)
        self.assertEqual(audit_outbox(self.config, NODE, migrate=True).legacy, 0)
        self.assertEqual(self.snapshot(), (version, rows))
        with closing(Outbox(self.config)) as outbox:
            self.assertEqual(outbox.size, result.final_bytes)
            self.assertEqual(outbox.next_record({})[2], rows[0][3])

    def test_bad_second_row_rolls_back_everything(self):
        original = self.snapshot()[1][1][3]
        data = json.loads(original)
        bad = ["{", "null", original.replace("{", '{"node_id":"x",', 1),
               original.replace("74.1", "NaN"), original.replace("74.1", "101"),
               original.replace("74.1", "1e999"),
               json.dumps(dict(data, data=dict(data["data"], light_lux=False))),
               json.dumps(dict(data, extra="x" * 32768))]
        for update in ({"source": "esp32"}, {"source": None}, {"source": ""}, {"node_id": "other"},
                       {"record_id": "other"}, {"received_at": "wrong"}, {"session_id": ""},
                       {"sequence": True}, {"gateway_session_id": None}, {"message_type": "HB"}, {"data": {}}):
            bad.append(json.dumps({**data, **update}))
        for index, raw in enumerate(bad):
            with self.subTest(case=index):
                with closing(sqlite3.connect(self.path)) as db, db:
                    db.execute("UPDATE outbox SET payload=?, size=length(CAST(topic || ? AS BLOB)) WHERE id=2",
                               (raw, raw))
                before = self.snapshot()
                with self.assertRaisesRegex(ValueError, "outbox row 2"):
                    audit_outbox(self.config, NODE, migrate=True)
                self.assertEqual(before, self.snapshot())

    def test_multiple_pages_with_gaps_and_rollback(self):
        env = packet("environment")
        del env["source"]
        with closing(sqlite3.connect(self.path)) as db, db:
            for i in range(300):
                record_id = f"{i:032x}"
                topic = f"slopewatch/v1/nodes/{NODE}/telemetry/environment"
                raw = json.dumps(dict(env, sequence=i, record_id=record_id))
                db.execute("INSERT INTO outbox VALUES(?,?,?,?,1,1000,0,0,?)",
                           (10 + i * 2, record_id, topic, raw, len(topic + raw)))
            db.execute("UPDATE outbox SET topic='wrong' WHERE id=608")
        original = self.snapshot()
        with self.assertRaisesRegex(ValueError, "outbox row 608"):
            audit_outbox(self.config, NODE, migrate=True)
        self.assertEqual(original, self.snapshot())
        with closing(sqlite3.connect(self.path)) as db, db:
            db.execute("UPDATE outbox SET topic=? WHERE id=608", (topic,))
        result = audit_outbox(self.config, NODE, migrate=True)
        self.assertEqual((result.records, result.legacy), (303, 302))
        self.assertEqual(audit_outbox(self.config, NODE).legacy, 0)

    def test_database_failure_rolls_back_before_version_change(self):
        with closing(sqlite3.connect(self.path)) as db:
            db.execute("""CREATE TRIGGER fail_second BEFORE UPDATE ON outbox WHEN old.id=2
                          BEGIN SELECT RAISE(ABORT,'simulated failure'); END""")
        before = self.snapshot()
        with self.assertRaisesRegex(RuntimeError, "simulated failure"):
            audit_outbox(self.config, NODE, migrate=True)
        self.assertEqual(before, self.snapshot())

    @patch("landslided.__main__.SerialReceiver")
    @patch("landslided.__main__.MqttPublisher")
    def test_cli_without_network_serial_or_secrets(self, mqtt, uart):
        with self.assertRaisesRegex(ValueError, "legacy outbox"):
            run(load_config(self.toml), Event())
        with self.assertLogs("landslided", level="INFO") as output:
            for action in ("--check-outbox", "--migrate-outbox", "--check-outbox"):
                self.assertEqual(self.cli(action), 0)
        self.assertIn("needs_source=2", str(output.output))
        self.assertIn("migrated=2", str(output.output))
        self.assertIn("needs_source=0", str(output.output))
        mqtt.assert_not_called()
        uart.assert_not_called()

    def test_missing_path_is_never_created(self):
        missing = self.path.with_suffix(".missing")
        with self.assertRaises(RuntimeError):
            audit_outbox(StorageConfig(path=str(missing)), NODE, migrate=True)
        self.assertFalse(missing.exists())
