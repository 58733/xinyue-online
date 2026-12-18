#!/usr/bin/env python3
"""
新月同行玩家中心 & 运营后台 —— 本地一站式预览服务（纯标准库，无依赖）。

用法：
    python3 serve_site.py --site ../gm-base/dist --api http://127.0.0.1:18080 --port 8080

行为：
  - /portal/* /platform/* /auth/* /bootstrap /admin/*  → 反向代理到 Go 后端 (--api)
  - 其余路径 → 托管前端静态站点 (--site)，SPA fallback 到 index.html
这样浏览器只需访问一个端口，前后端同源，localStorage 的 token 正常工作。
"""
import argparse
import http.server
import socketserver
import urllib.request
import urllib.error
import os
import sys
from pathlib import Path

API_PREFIXES = ("/portal", "/platform", "/auth", "/bootstrap", "/admin", "/asset", "/game", "/healthz")

class Handler(http.server.SimpleHTTPRequestHandler):
    site = Path(".")
    api = "http://127.0.0.1:18080"

    def do_GET(self): self._handle()
    def do_POST(self): self._handle()
    def do_PUT(self): self._handle()
    def do_DELETE(self): self._handle()
    def do_OPTIONS(self): self._send_cors(204); self.end_headers()

    def _is_api(self):
        return any(self.path == p or self.path.startswith(p + "/") or self.path.startswith(p + "?") for p in API_PREFIXES)

    def _handle(self):
        if self._is_api():
            self._proxy()
        else:
            self._static()

    def _proxy(self):
        url = self.api.rstrip("/") + self.path
        length = int(self.headers.get("Content-Length", 0))
        body = self.rfile.read(length) if length else None
        req = urllib.request.Request(url, data=body, method=self.command)
        for k, v in self.headers.items():
            if k.lower() in ("host", "content-length", "connection"):
                continue
            req.add_header(k, v)
        try:
            with urllib.request.urlopen(req, timeout=20) as resp:
                data = resp.read()
                self.send_response(resp.status)
                ctype = resp.headers.get("Content-Type", "application/json; charset=utf-8")
                self.send_header("Content-Type", ctype)
                self.send_header("Content-Length", str(len(data)))
                self._cors_headers()
                self.end_headers()
                self.wfile.write(data)
        except urllib.error.HTTPError as e:
            data = e.read()
            self.send_response(e.code)
            self.send_header("Content-Type", e.headers.get("Content-Type", "application/json; charset=utf-8"))
            self.send_header("Content-Length", str(len(data)))
            self._cors_headers()
            self.end_headers()
            self.wfile.write(data)
        except Exception as e:
            msg = ('{"error":"upstream: %s"}' % str(e)).encode()
            self.send_response(502)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(msg)))
            self._cors_headers()
            self.end_headers()
            self.wfile.write(msg)

    def _static(self):
        path = self.path.split("?", 1)[0]
        target = self.site / path.lstrip("/")
        if target.is_dir() or not target.exists():
            target = self.site / "index.html"  # SPA fallback
        if not target.exists():
            self.send_error(404); return
        data = target.read_bytes()
        self.send_response(200)
        ctype = self.guess_type(str(target))
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self._cors_headers()
        self.end_headers()
        self.wfile.write(data)

    def _cors_headers(self):
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Admin-Token")
        self.send_header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")

    def _send_cors(self, code):
        self.send_response(code)
        self._cors_headers()

    def log_message(self, fmt, *args):
        pass  # 静默

class ReusableTCPServer(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--site", default="../gm-base/dist")
    ap.add_argument("--api", default="http://127.0.0.1:18080")
    ap.add_argument("--port", type=int, default=8080)
    args = ap.parse_args()
    Handler.site = Path(args.site).resolve()
    Handler.api = args.api
    if not (Handler.site / "index.html").exists():
        print("ERROR: 前端目录无 index.html:", Handler.site, file=sys.stderr)
        sys.exit(1)
    with ReusableTCPServer(("0.0.0.0", args.port), Handler) as httpd:
        print(f"[site] 前端预览 http://0.0.0.0:{args.port}  (站点={Handler.site}, 后端={Handler.api})", flush=True)
        httpd.serve_forever()

if __name__ == "__main__":
    main()
