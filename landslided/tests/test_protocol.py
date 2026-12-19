import json
import unittest
from binascii import crc_hqx

from landslided.config import HealthConfig
from landslided.health import Health, SequenceTracker
from landslided.models import Environment, Heartbeat, Motion, envelope
from landslided.protocol import ChecksumError, FrameError, StreamParser, decode


def frame(body: bytes) -> bytes:
    return b"$" + body + f"*{crc_hqx(body, 0xFFFF):04X}\r\n".encode("ascii")


class ProtocolTests(unittest.TestCase):
    def test_decoding_and_serialization(self):
        motion = decode(b"$SW,1,MOT,0,0,38,213,-1474,-2493,5,12,4*8D3D\r\n")
        self.assertEqual(motion, Motion(0, 0, 0.038, 0.213, -1.474, -2.493, 5, 12, 4))
        env = decode(frame(b"SW,1,ENV,1,100,-430,7820,3872,0,7"))
        self.assertEqual(env, Environment(1, 100, -4.3, 78.2, 3872, None, 7))
        heartbeat = decode(frame(b"SW,1,HB,2,100,13280,1"))
        self.assertEqual(heartbeat, Heartbeat(2, 100, 13280, 1))
        self.assertTrue(heartbeat.payload()["uart_tx_error"])
        payload = json.loads(json.dumps(envelope(env, "duo-1", "session", "2026-12-19T00:00:00Z")))
        self.assertEqual(payload["schema_version"], 1)
        self.assertEqual(payload["sequence"], 1)
        self.assertEqual(payload["mcu_uptime_ms"], 100)
        self.assertEqual(payload["session_id"], "session")
        self.assertIsNone(payload["data"]["soil_raw"])
        failed = decode(frame(b"SW,1,MOT,3,0,0,0,0,0,16,12,4"))
        self.assertIsNone(failed.rms_g)
        self.assertEqual(failed.impact_events, 4)

    def test_malformed_frames(self):
        for body in (
            b"SW,2,HB,0,0,10,0", b"SW,1,XYZ,0,0,10,0", b"SW,1,HB,0,0,10",
            b"SW,1,HB,4294967296,0,10,0", b"SW,1,HB,+1,0,10,0", b"SW,1,HB,0,0,10,256",
            b"SW,1,ENV,0,0,2222,5555,4096,0,7", b"SW,1,MOT,0,0,0,0,180002,0,0,0,0",
        ):
            with self.subTest(body=body), self.assertRaises(FrameError):
                decode(frame(body))
        valid = frame(b"SW,1,HB,0,0,10,0")
        with self.assertRaises(ChecksumError):
            decode(valid.replace(b",10,", b",11,"))
        with self.assertRaises(FrameError):
            decode(valid[:-2] + b"\n")

    def test_fragmentation_and_resynchronization(self):
        parser = StreamParser()
        valid = frame(b"SW,1,HB,3,20,10,0")
        other = frame(b"SW,1,HB,4,21,10,0")
        self.assertEqual(parser.feed(b"noise$partial" + b"$" + b"x" * 300 + valid[:8]), [])
        self.assertEqual(parser.feed(valid[8:] + other), [Heartbeat(3, 20, 10, 0), Heartbeat(4, 21, 10, 0)])
        parser.feed(valid.replace(b",10,", b",11,") + b"$partial")
        parser.reset()
        self.assertEqual(parser.stats.frames_received, 2)
        self.assertEqual(parser.stats.crc_errors, 1)
        self.assertEqual(parser.stats.framing_errors, 3)


class HealthTests(unittest.TestCase):
    def test_wrap_gap_and_restart(self):
        tracker = SequenceTracker()
        session = tracker.session_id
        self.assertTrue(tracker.observe(Heartbeat(0xFFFFFFFF, 0xFFFFFFF0, 12, 0)))
        self.assertTrue(tracker.observe(Heartbeat(0, 0x20, 12, 0)))
        self.assertTrue(tracker.observe(Heartbeat(3, 5000, 12, 0)))
        self.assertEqual(tracker.stats.missing_frames, 2)
        self.assertFalse(tracker.observe(Heartbeat(3, 5000, 12, 0)))
        self.assertEqual(tracker.session_id, session)
        self.assertTrue(tracker.observe(Heartbeat(0, 200, 12, 0)))
        self.assertNotEqual(tracker.session_id, session)
        self.assertEqual(tracker.stats.suspected_mcu_restarts, 1)

    def test_stale_capture_despite_recent_traffic(self):
        health = Health(HealthConfig())
        health.observe(Motion(1, 100, 0, 0, 0, 0, 4, 0, 0), 1.0)
        health.observe(Heartbeat(2, 102, 42, 0), 2.0)
        health.observe(Motion(3, 100, 0, 0, 0, 0, 4, 0, 0), 4.9)
        report = health.report(5.0, True, True)
        self.assertTrue(report["motion_stale"])
        self.assertAlmostEqual(report["last_received_age_s"]["MOT"], 0.1)
        self.assertFalse(report["heartbeat_missing"])
        self.assertTrue(health.report(17.0, True, False)["heartbeat_missing"])
