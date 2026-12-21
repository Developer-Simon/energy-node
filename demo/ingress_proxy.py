#!/usr/bin/env python3
"""Ingress-Proxy vor dem Dashboard, fuer die Form des Add-ons.

Das Dashboard nimmt in der Add-on-Form nur Anfragen des Ingress-Proxys an,
die den Header X-Remote-User-Id tragen. Ein Browser sendet ihn nicht, also
kommt ohne diesen Proxy ingress_user_missing. Dieser Proxy steht zwischen
Browser und Dashboard, setzt die Benutzer-Header (ersetzt, was der Browser
schickt) und reicht alles andere unveraendert durch, auch Ereignisstroeme (SSE).

    python3 demo/ingress_proxy.py                       # Standard: 127.0.0.1:18310
    python3 demo/ingress_proxy.py --listen 18311 --user-name anna

Dann http://127.0.0.1:18310 oeffnen. Nur Standardbibliothek, wie die Fakes.
"""

from __future__ import annotations

import argparse
import http.client
import http.server
import ssl
from urllib.parse import urlsplit

HOP = {"connection", "keep-alive", "transfer-encoding", "upgrade", "proxy-connection",
       "te", "trailer", "content-length", "host"}
INGRESS_HEADERS = {"x-remote-user-id", "x-remote-user-name", "x-remote-user-groups", "x-forwarded-proto"}


def make_handler(upstream: str, user_id: str = "demo-admin", user_name: str = "admin",
                 groups: str = "system-admin"):
    target = urlsplit(upstream)
    secure = target.scheme == "https"
    port = target.port or (443 if secure else 80)
    # Die Demo hat ein selbstsigniertes Zertifikat.
    insecure = ssl.create_default_context()
    insecure.check_hostname = False
    insecure.verify_mode = ssl.CERT_NONE
    ingress = {
        "X-Remote-User-Id": user_id,
        "X-Remote-User-Name": user_name,
        "X-Remote-User-Groups": groups,
        "X-Forwarded-Proto": "https",
    }

    class Handler(http.server.BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, fmt, *args):  # nur Fehler und Warnungen
            pass

        def proxy(self) -> None:
            length = int(self.headers.get("Content-Length") or 0)
            body = self.rfile.read(length) if length else None
            headers = {k: v for k, v in self.headers.items()
                       if k.lower() not in HOP and k.lower() not in INGRESS_HEADERS}
            own = f"http://{self.headers.get('Host', '')}"
            for key in ("Origin", "Referer"):
                if key in headers:
                    headers[key] = headers[key].replace(own, upstream)
            headers.update(ingress)
            headers["Host"] = target.netloc
            if secure:
                conn = http.client.HTTPSConnection(target.hostname, port, context=insecure, timeout=None)
            else:
                conn = http.client.HTTPConnection(target.hostname, port, timeout=None)
            try:
                conn.request(self.command, self.path, body=body, headers=headers)
                self.relay(conn.getresponse())
            except (BrokenPipeError, ConnectionResetError):
                pass
            finally:
                conn.close()

        def relay(self, up: http.client.HTTPResponse) -> None:
            # Streamt die Antwort stueckweise durch, damit Ereignisstroeme (SSE) nicht haengen.
            self.send_response(up.status, up.reason)
            for k, v in up.getheaders():
                if k.lower() not in HOP:
                    self.send_header(k, v)
            if self.command == "HEAD" or up.status in (204, 304):
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            self.send_header("Transfer-Encoding", "chunked")
            self.end_headers()
            while chunk := up.read1(65536):
                self.wfile.write(b"%x\r\n%s\r\n" % (len(chunk), chunk))
                self.wfile.flush()
            self.wfile.write(b"0\r\n\r\n")

        do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = do_HEAD = do_OPTIONS = proxy

    return Handler


def main() -> None:
    parser = argparse.ArgumentParser(description="Ingress-Proxy vor dem Dashboard (Add-on-Form)")
    parser.add_argument("--listen", type=int, default=18310, help="Port auf 127.0.0.1 (Standard 18310)")
    parser.add_argument("--upstream", default="https://127.0.0.1:18200", help="Dashboard-Adresse")
    parser.add_argument("--user-id", default="demo-admin", help="Wert fuer X-Remote-User-Id")
    parser.add_argument("--user-name", default="admin", help="Wert fuer X-Remote-User-Name")
    args = parser.parse_args()

    handler = make_handler(args.upstream, args.user_id, args.user_name)
    server = http.server.ThreadingHTTPServer(("127.0.0.1", args.listen), handler)
    server.daemon_threads = True
    print(f"Ingress-Proxy: http://127.0.0.1:{args.listen} -> {args.upstream}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
