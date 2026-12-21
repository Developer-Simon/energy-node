"""Ingress-Proxy der Add-on-Form (demo/ingress_proxy.py)."""

import http.client
import http.server
import json
import sys
import threading
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

import ingress_proxy  # noqa: E402

received = []


class Upstream(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def _record(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length else b""
        received.append({"method": self.command, "path": self.path,
                         "headers": {k.lower(): v for k, v in self.headers.items()}, "body": body})
        return body

    def do_POST(self):
        body = self._record()
        data = json.dumps({"echo": body.decode()}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        self._record()
        if self.path.startswith("/stream"):
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Transfer-Encoding", "chunked")
            self.end_headers()
            for part in (b"event: a\ndata: 1\n\n", b"event: b\ndata: 2\n\n", b"event: c\ndata: 3\n\n"):
                self.wfile.write(b"%x\r\n%s\r\n" % (len(part), part))
                self.wfile.flush()
            self.wfile.write(b"0\r\n\r\n")
            return
        data = b"ok"
        self.send_response(200)
        self.send_header("Set-Cookie", "sid=abc; Path=/; Secure")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def start(server):
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server


def setup_module(module):
    global upstream, proxy
    upstream = start(http.server.ThreadingHTTPServer(("127.0.0.1", 0), Upstream))
    upstream.daemon_threads = True
    url = f"http://127.0.0.1:{upstream.server_address[1]}"
    proxy = start(http.server.ThreadingHTTPServer(("127.0.0.1", 0), ingress_proxy.make_handler(url)))
    proxy.daemon_threads = True


def teardown_module(module):
    proxy.shutdown()
    proxy.server_close()
    upstream.shutdown()
    upstream.server_close()


def client():
    return http.client.HTTPConnection("127.0.0.1", proxy.server_address[1], timeout=5)


def test_ingress_headers_are_added():
    received.clear()
    conn = client()
    conn.request("GET", "/api/v1/status")
    conn.getresponse().read()
    headers = received[-1]["headers"]
    assert headers["x-remote-user-id"] == "demo-admin"
    assert headers["x-remote-user-name"] == "admin"
    assert headers["x-remote-user-groups"] == "system-admin"
    assert headers["x-forwarded-proto"] == "https"


def test_client_sent_user_header_is_overridden():
    received.clear()
    conn = client()
    conn.request("GET", "/x", headers={"X-Remote-User-Id": "mallory", "X-Forwarded-Proto": "http"})
    conn.getresponse().read()
    headers = received[-1]["headers"]
    assert headers["x-remote-user-id"] == "demo-admin"
    assert headers["x-forwarded-proto"] == "https"


def test_post_body_is_relayed():
    received.clear()
    conn = client()
    conn.request("POST", "/api/v1/form", body=b'{"a": 1}', headers={"Content-Type": "application/json"})
    response = conn.getresponse()
    assert json.loads(response.read()) == {"echo": '{"a": 1}'}
    assert received[-1]["method"] == "POST"
    assert received[-1]["body"] == b'{"a": 1}'


def test_stream_is_relayed_chunked():
    conn = client()
    conn.request("GET", "/stream/events")
    response = conn.getresponse()
    assert response.getheader("Transfer-Encoding") == "chunked"
    assert response.getheader("Content-Type") == "text/event-stream"
    assert response.read() == b"event: a\ndata: 1\n\nevent: b\ndata: 2\n\nevent: c\ndata: 3\n\n"


def test_set_cookie_is_passed_unchanged():
    conn = client()
    conn.request("GET", "/login")
    response = conn.getresponse()
    response.read()
    assert response.getheader("Set-Cookie") == "sid=abc; Path=/; Secure"


def test_own_origin_is_rewritten_to_upstream():
    received.clear()
    conn = client()
    host = f"127.0.0.1:{proxy.server_address[1]}"
    conn.request("POST", "/api/v1/form", body=b"{}", headers={"Origin": f"http://{host}", "Host": host})
    conn.getresponse().read()
    assert received[-1]["headers"]["origin"] == f"http://127.0.0.1:{upstream.server_address[1]}"
