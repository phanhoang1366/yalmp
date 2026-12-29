"""Build the real firmware task bodies with deterministic host HAL and RTOS stubs."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
HERE = ROOT / "Core/Tests"
BUILD = ROOT / "build/firmware-tests"
sys.path[:0] = [str(ROOT / p) for p in ("landslided", "landslided/vendor")]

from landslided.config import HealthConfig
from landslided.health import Health
from landslided.models import envelope
from landslided.protocol import StreamParser


class FirmwareTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        BUILD.mkdir(parents=True, exist_ok=True)
        # firmware.c provides the host definitions for these device headers.
        for name in "FreeRTOS task main cmsis_os cmsis_os2 adc i2c usart".split():
            (BUILD / (name + ".h")).write_text("")
        cc = os.environ.get("CC") or shutil.which("gcc") or shutil.which("clang")
        cls.programs = []
        for diagnostics in (0, 1):
            exe = BUILD / (f"firmware-{diagnostics}" + (".exe" if os.name == "nt" else ""))
            subprocess.run([cc, "-std=c11", "-Wall", "-Werror", "-I", str(BUILD),
                            "-ICore/Src", "-ICore/Inc", f"-DSLOPE_STACK_DIAGNOSTICS={diagnostics}",
                            "Core/Tests/firmware.c", "Core/Src/ssp.c", "-lm", "-o", str(exe)],
                           cwd=ROOT, check=True)
            cls.programs.append(exe)

    def scenario(self, name, arg=0):
        results = [subprocess.check_output([str(exe), name, str(arg)], timeout=5).replace(b"\r", b"")
                   for exe in self.programs]
        self.assertEqual(*results)
        return results[0]

    def test_original_nominal_trace(self):
        self.assertEqual(self.scenario("nominal"), (HERE / "nominal.txt").read_bytes().replace(b"\r", b""))

    def test_boundaries(self):
        for name, cases in {"step": [0, 3, 4, 16], "gap": [1, 50, 99, 100],
                            "span": [939, 940, 1040, 1041], "jitter": [0]}.items():
            for n in cases:
                with self.subTest(name=name, n=n):
                    self.scenario(name, n)

    def test_recovery(self):
        for n in (1, 2, 3):
            self.scenario("i2c", n)
        for name in ("held", "first", "outage"):
            self.scenario(name)

    def test_invalid_ssp_through_gateway(self):
        health = Health(HealthConfig())
        for name, n in [("timeout", 1), ("timeout", 2), ("timeout", 3), ("detector", 0)]:
            with self.subTest(name=name, n=n):
                parser = StreamParser()
                good = parser.feed(self.scenario("nominal").replace(b"\n", b"\r\n"))[0]
                health.observe(good, 1)
                self.assertFalse(health.report(1, True, True)["motion_stale"])
                bad, = parser.feed(self.scenario(name, n).replace(b"\n", b"\r\n"))
                health.observe(bad, 2)
                self.assertTrue(health.report(2, True, True)["motion_stale"])
                data = envelope(bad, "test", "session", "2026-12-19T12:34:56.000Z")["data"]
                self.assertTrue(data["overrun"])
                self.assertFalse(data["valid"] or data["impact"] or data["vibration_active"])
                for key in ("rms_g", "peak_g", "roll_deg", "pitch_deg"):
                    self.assertIsNone(data[key])
                self.assertEqual(data["vibration_events"], int(name == "detector"))

    def test_startup_and_fatal_hooks(self):
        self.scenario("startup")
        self.scenario("null")
        for optional in (0, 1):
            self.scenario("optional", optional)
        for reason in (1, 2, 3, 4, 5, 7, 8):
            self.scenario("failure", reason)
