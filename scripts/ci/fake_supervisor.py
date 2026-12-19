"""Fake Supervisor API for scripts/ci/container_smoke.sh: ping and the MQTT service."""
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

RESPONSES = {
    "/supervisor/ping": {},
    "/services/mqtt": {
        "host": "smoke-mosquitto",
        "port": 1885,
        "username": "smoke-addon",
        "password": "smoke-secret",
    },
}


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        data = RESPONSES.get(self.path)
        ok = data is not None and self.headers.get("Authorization") == "Bearer smoke-token"
        body = json.dumps({"result": "ok", "data": data} if ok else {"result": "error"}).encode()
        self.send_response(200 if ok else 404)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


ThreadingHTTPServer(("127.0.0.1", 8800), Handler).serve_forever()
