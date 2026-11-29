"""Die Tests beenden ihre Testserver ohne Wartezeit (siehe conftest.py)."""

import http.server
import threading
import time


def test_shutdown_does_not_wait_for_a_slow_poll():
    start = time.monotonic()
    for _ in range(5):
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), http.server.BaseHTTPRequestHandler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)
    assert time.monotonic() - start < 0.6
