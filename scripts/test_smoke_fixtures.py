"""Loopback regressions for the TLS fixtures embedded in smoke.sh."""

import os
from pathlib import Path
import socket
import ssl
import subprocess
import sys
import tempfile
import time
import unittest


class SmokeFixtureTests(unittest.TestCase):
    def test_trace_tls_listener_recovers_after_client_disconnect(self):
        script = Path(__file__).with_name("smoke.sh").read_text()
        marker = 'cat > "$WORK_DIR/trace.py" <<\'PY\'\n'
        self.assertEqual(script.count(marker), 1)
        fixture_source = script.split(marker, 1)[1].split("\nPY\n", 1)[0]
        host = "127.0.0.1"
        fixture_source = fixture_source.replace("127.0.0.1", host)

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            certificate = root / "fixture.crt"
            key = root / "fixture.key"
            fixture = root / "trace.py"
            fixture.write_text(fixture_source)
            subprocess.run(
                [
                    "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                    "-days", "1", "-subj", "/CN=localhost",
                    "-addext", "subjectAltName=DNS:localhost",
                    "-keyout", str(key), "-out", str(certificate),
                ],
                check=True,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            with socket.socket() as reservation:
                reservation.bind((host, 0))
                port = reservation.getsockname()[1]

            stderr_path = root / "trace.stderr"
            with stderr_path.open("wb") as errors:
                process = subprocess.Popen(
                    [sys.executable, "-B", str(fixture), str(port), str(certificate), str(key)],
                    stdout=subprocess.DEVNULL,
                    stderr=errors,
                    env={k: v for k, v in os.environ.items() if not k.startswith("PRISM_")},
                )
                try:
                    context = ssl.create_default_context(cafile=str(certificate))
                    request = b"GET /self HTTP/1.1" + bytes((13, 10))
                    request += b"Host: localhost" + bytes((13, 10))
                    request += b"Connection: close" + bytes((13, 10, 13, 10))
                    ready = False
                    for _ in range(40):
                        if process.poll() is not None:
                            self.fail("TLS trace fixture exited during startup")
                        try:
                            with socket.create_connection((host, port), timeout=1) as raw:
                                with context.wrap_socket(raw, server_hostname="localhost") as client:
                                    client.settimeout(1)
                                    client.sendall(request)
                                    response = bytearray()
                                    while True:
                                        chunk = client.recv(4096)
                                        if not chunk:
                                            break
                                        response.extend(chunk)
                            if b"200 OK" in response and b"Content-Length:" in response:
                                ready = True
                                break
                        except (OSError, ssl.SSLError):
                            time.sleep(0.05)
                    self.assertTrue(ready, "TLS trace fixture did not become ready")

                    for _ in range(3):
                        with socket.create_connection((host, port), timeout=1):
                            pass
                        with socket.create_connection((host, port), timeout=1) as raw:
                            with context.wrap_socket(raw, server_hostname="localhost") as client:
                                client.settimeout(2)
                                client.sendall(request)
                                response = bytearray()
                                while True:
                                    chunk = client.recv(4096)
                                    if not chunk:
                                        break
                                    response.extend(chunk)
                        self.assertIn(b"200 OK", response)
                        self.assertIn(b"Content-Length:", response)
                    self.assertIsNone(process.poll(), "TLS trace fixture must keep serving")
                finally:
                    if process.poll() is None:
                        process.terminate()
                    process.wait(timeout=5)

    def test_tls_proxy_listener_recovers_after_client_disconnect(self):
        script = Path(__file__).with_name("smoke.sh").read_text()
        marker = 'cat > "$WORK_DIR/proxy.py" <<\'PY\'\n'
        self.assertEqual(script.count(marker), 1)
        fixture_source = script.split(marker, 1)[1].split("\nPY\n", 1)[0]
        host = "127.0.0.1"
        fixture_source = fixture_source.replace("[IP]", host)

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            certificate = root / "fixture.crt"
            key = root / "fixture.key"
            fixture = root / "proxy.py"
            fixture.write_text(fixture_source)
            subprocess.run(
                [
                    "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                    "-days", "1", "-subj", "/CN=localhost",
                    "-addext", "subjectAltName=DNS:localhost",
                    "-keyout", str(key), "-out", str(certificate),
                ],
                check=True,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            with socket.socket() as reservation:
                reservation.bind((host, 0))
                port = reservation.getsockname()[1]

            stderr_path = root / "proxy.stderr"
            with stderr_path.open("wb") as errors:
                process = subprocess.Popen(
                    [sys.executable, "-B", str(fixture), str(port), str(certificate), str(key), "1"],
                    stdout=subprocess.DEVNULL,
                    stderr=errors,
                    env={k: v for k, v in os.environ.items() if not k.startswith("PRISM_")},
                )
                try:
                    context = ssl.create_default_context(cafile=str(certificate))
                    ready = False
                    for _ in range(40):
                        if process.poll() is not None:
                            self.fail("TLS proxy fixture exited during startup")
                        try:
                            with socket.create_connection((host, port), timeout=1) as raw:
                                with context.wrap_socket(raw, server_hostname="localhost"):
                                    pass
                            ready = True
                            break
                        except (OSError, ssl.SSLError):
                            time.sleep(0.05)
                    self.assertTrue(ready, "TLS proxy fixture did not become ready")

                    with socket.create_connection((host, port), timeout=1):
                        pass
                    time.sleep(0.2)
                    self.assertIsNone(process.poll(), "TLS proxy listener must survive a client disconnect")

                    with socket.create_connection((host, port), timeout=1) as raw:
                        with context.wrap_socket(raw, server_hostname="localhost"):
                            pass
                    self.assertIsNone(process.poll(), "TLS proxy fixture must accept a later client")
                finally:
                    if process.poll() is None:
                        process.terminate()
                    process.wait(timeout=5)


if __name__ == "__main__":
    unittest.main()
