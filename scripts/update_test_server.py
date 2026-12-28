#!/usr/bin/env python3
"""Stands in for GitHub in the update tests: serves the packages in DIR as the latest release.

  update_test_server.py DIR VERSION PORT [--limited]      (--limited: the API answers 403, as GitHub does after 60 questions an hour)

Only a program built with the tag updatetest looks here (internal/update/testserver.go, MORMIVIEW_UPDATE_SERVER=http://127.0.0.1:PORT).
"""
import hashlib, http.server, json, os, sys

folder, version, port = sys.argv[1], sys.argv[2], int(sys.argv[3])
limited = "--limited" in sys.argv
files = {n: open(os.path.join(folder, n), "rb").read() for n in os.listdir(folder) if n.startswith("mormiview") and version in n}
files["SHA256SUMS.txt"] = "".join(f"{hashlib.sha256(b).hexdigest()}  {n}\n" for n, b in files.items()).encode()


class H(http.server.BaseHTTPRequestHandler):
    def answer(self, code, body=b"", **headers):
        self.send_response(code)
        for k, v in headers.items():
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        base, dl = f"http://127.0.0.1:{port}", f"/releases/download/v{version}/"
        if self.path == "/api/repos/mormitech/mormiview/releases/latest":
            if limited:
                return self.answer(403, b"rate limit exceeded")
            assets = [{"name": n, "browser_download_url": base + dl + n, "size": len(b)} for n, b in files.items()]
            return self.answer(200, json.dumps({"tag_name": "v" + version, "assets": assets}).encode())
        if self.path == "/releases/latest":
            return self.answer(302, Location=f"{base}/releases/tag/v{version}")
        if self.path == f"/releases/tag/v{version}":
            return self.answer(200, b"the page of the release")
        if self.path.startswith(dl) and self.path[len(dl):] in files:
            return self.answer(200, files[self.path[len(dl):]])
        self.answer(404)


print("serving", ", ".join(files), "limited" if limited else "", flush=True)
http.server.ThreadingHTTPServer(("127.0.0.1", port), H).serve_forever()
