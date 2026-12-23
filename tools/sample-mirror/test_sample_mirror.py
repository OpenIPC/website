#!/usr/bin/env python3
"""sample-mirror against a site of its own on 127.0.0.1.

    python3 tools/sample-mirror/test_sample_mirror.py
"""
import http.server
import io
import json
import os
import subprocess
import sys
import tarfile
import tempfile
import threading
import unittest

TOOL = os.path.join(os.path.dirname(os.path.abspath(__file__)), "sample-mirror")
A, B, C = "s-aaaaaaaaaa", "s-bbbbbbbbbb", "s-cccccccccc"


class Site(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def answer(self, code, body, headers=()):
        self.send_response(code)
        for k, v in headers:
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        s = self.server
        if self.headers["Authorization"] != "Bearer oipc_test":
            return self.answer(401, b"{}")
        if s.fault == "redirect":
            return self.answer(301, b"", [("Location", "http://127.0.0.1:9/")])
        after = self.path.partition("after=")[2]
        if s.fault == "page2" and after:
            return self.answer(500, b"{}")
        ids = [i for i in sorted(s.ids) if i > after]
        page = ids[:2]
        self.answer(200, json.dumps({"samples": [{"id": i, "camera": "k-1"} for i in page], "complete": len(ids) <= 2}).encode())

    def do_POST(self):
        s = self.server
        ids = [i for i in json.loads(self.rfile.read(int(self.headers["Content-Length"])))["ids"] if i in s.ids]
        out = io.BytesIO()
        with tarfile.open(fileobj=out, mode="w") as tar:
            def put(name, b):
                h = tarfile.TarInfo(name)
                h.size = len(b)
                tar.addfile(h, io.BytesIO(b))
            for i in ids:
                put(i + "/sample.json", b"{}")
                put(i + "/frame.jpg", i.encode() * 100)
                put(i + "/regions/1.jpg", b"r")
            if s.fault == "escape":
                put("../evil", b"x")
            if s.fault != "no end":
                put("end.json", json.dumps({"ids": ids}).encode())
        b = out.getvalue()
        self.answer(200, b[:1500] if s.fault == "cut" else b)


class Mirror(unittest.TestCase):
    def setUp(self):
        self.site = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Site)
        self.site.ids, self.site.fault = {A, B, C}, None
        threading.Thread(target=self.site.serve_forever, daemon=True).start()
        self.tmp = tempfile.TemporaryDirectory()
        self.dest = os.path.join(self.tmp.name, "m")

    def tearDown(self):
        self.site.shutdown()
        self.site.server_close()
        self.tmp.cleanup()

    def run_(self, *args, ok=True, env=None):
        r = subprocess.run([sys.executable, TOOL, *args, "--dest", self.dest], capture_output=True, text=True,
                           env={**os.environ, "OPENIPC_SAMPLES_TOKEN": "oipc_test", "no_proxy": "127.0.0.1", **(env or {})})
        self.assertEqual(r.returncode == 0, ok, r.stdout + r.stderr)
        return r.stdout + r.stderr

    def sync(self, **k):
        return self.run_("sync", "--site", f"http://127.0.0.1:{self.site.server_port}", **k)

    def raw(self):
        return set(os.listdir(os.path.join(self.dest, "raw")))

    def write(self, rel, text):
        p = os.path.join(self.dest, rel)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "w") as f:
            f.write(text)
        return p

    def test_a_sync_brings_what_is_missing_and_status_says_so(self):
        self.run_("status", ok=False)
        self.assertIn("3 fetched", self.sync())
        self.assertEqual(self.raw(), {A, B, C})
        with open(os.path.join(self.dest, "raw", A, "frame.jpg"), "rb") as f:
            self.assertEqual(f.read(), A.encode() * 100)
        self.assertEqual(os.stat(self.dest).st_mode & 0o777, 0o700)
        self.assertIn("0 fetched", self.sync())
        self.run_("status")

    def test_a_deleted_sample_goes_with_all_that_was_made_of_it(self):
        self.sync()
        crop = self.write(f"derived/crops/{A}-1.jpg", "x")
        kept = self.write(f"derived/crops/{B}-1.jpg", "x")
        self.write(f"derived/work/{A}/deep/1.jpg", "x")
        rows = self.write("manifests/train.jsonl", "".join(json.dumps({"sample": s, "text": "1"}) + "\n" for s in (A, B, A)))
        self.site.ids.remove(A)
        self.assertIn("1 deleted", self.sync())
        self.assertEqual(self.raw(), {B, C})
        self.assertFalse(os.path.exists(crop) or os.path.exists(os.path.join(self.dest, "derived/work", A)))
        self.assertTrue(os.path.exists(kept))
        for p in (rows, os.path.join(self.dest, "index.jsonl")):
            with open(p) as f:
                self.assertNotIn(A, f.read())

    def test_everything_deleted_on_the_site_is_deleted_here(self):
        self.sync()
        self.site.ids.clear()
        self.sync()
        self.assertEqual(self.raw(), set())

    def test_a_list_not_read_to_its_end_deletes_nothing(self):
        self.sync()
        self.site.ids.remove(A)
        for fault in ("page2", "redirect"):
            self.site.fault = fault
            self.site.ids.add("s-dddddddddd")
            self.sync(ok=False)
            self.assertEqual(self.raw(), {A, B, C})
        self.run_("sync", "--site", f"http://127.0.0.1:{self.site.server_port}", ok=False, env={"OPENIPC_SAMPLES_TOKEN": "bad"})
        self.assertEqual(self.raw(), {A, B, C})

    def test_an_archive_cut_short_or_odd_leaves_nothing_and_the_next_sync_mends_it(self):
        for fault in ("cut", "no end", "escape"):
            self.site.fault = fault
            self.sync(ok=False)
            self.assertEqual(self.raw(), set(), fault)
            self.assertFalse([d for d in os.listdir(self.dest) if d.startswith(".incoming")])
        self.assertFalse(os.path.exists(os.path.join(self.tmp.name, "evil")))
        self.site.fault = None
        self.sync()
        self.assertEqual(self.raw(), {A, B, C})

    def test_a_file_that_does_not_say_whose_it_is_is_told_of(self):
        self.sync()
        self.write("derived/labels.csv", "x")
        self.write("manifests/x.jsonl", '{"text": "1"}\n')
        out = self.run_("purge", ok=False)
        self.assertIn("labels.csv", out)
        self.assertIn("x.jsonl", out)

    def test_another_site_does_not_empty_a_mirror(self):
        self.sync()
        self.run_("sync", "--site", "https://dev.example.org", ok=False)
        self.assertEqual(self.raw(), {A, B, C})


if __name__ == "__main__":
    unittest.main()
