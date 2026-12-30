"""Exercise the agent certificate CLI with disposable keys."""

from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class AgentCerts(unittest.TestCase):
    def command(self, *args, ok=True):
        result = subprocess.run([sys.executable, Path(__file__).with_name("agent-certs.py"), *args],
                                capture_output=True, text=True)
        self.assertEqual(result.returncode == 0, ok, result.stderr)
        return result.stdout

    def test_lifecycle(self):
        with tempfile.TemporaryDirectory() as tmp:
            src, dst, new_ca = (Path(tmp) / s for s in ("src", "dst", "new-ca"))
            self.command("init", src, "--host", "agent.test", "--host", "::1",
                         "--client-name", "backend.test", "--ca-days", "180")
            snapshot = {p.name: p.read_bytes() for p in src.iterdir()}
            self.assertEqual(len(snapshot), 6)
            self.command("init", src, ok=False)
            self.command("renew", src, dst, "--days", "200", ok=False)
            self.assertFalse(dst.exists())
            self.command("renew", src, dst)
            for name in snapshot:
                self.assertEqual((src / name).read_bytes(), snapshot[name])
                self.assertFalse((dst / name).stat().st_mode & 0o077)
                if name.endswith(".key") or name == "ca.crt":
                    self.assertEqual((dst / name).read_bytes(), snapshot[name])
                else:
                    self.assertNotEqual((dst / name).read_bytes(), snapshot[name])
            self.command("renew", dst, new_ca, "--renew-ca")
            self.assertNotEqual((new_ca / "ca.crt").read_bytes(), snapshot["ca.crt"])
            info = self.command("check", new_ca)
            for value in ("agent.test", "::1", "backend.test"):
                self.assertIn(value, info)
            (dst / "backend.key").write_bytes(snapshot["agent.key"])
            self.command("check", dst, ok=False)
            self.command("renew", dst, Path(tmp) / "bad", ok=False)


if __name__ == "__main__":
    unittest.main()
