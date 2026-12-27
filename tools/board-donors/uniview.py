"""Capture Uniview's network cameras from its site.

  python uniview.py <capture-dir>

The site's own sitemap lists every product page; those under Network_Cameras
and PTZ_Cameras are fetched, except the security radars filed among them. Its
robots.txt allows /Products/ but for Dedicated and Backup_Products, which are
not asked for.

What it keeps is as capture.py says: every response, logged with its sha256,
and capture.json, which lists per page its address, its photo and its
datasheets. The user manual and quick guide are the same few files on every
page and are left out. A capture with a failed request writes no capture.json;
rerun it, and what was fetched is kept.
"""

import argparse
import html
import json
import os
import re
import sys
import urllib.parse

from capture import Capture, say

SITE = "https://global.uniview.com"
PAGE = re.compile(r"<loc>https?://[^/<]+(/Products/(?:Network|PTZ)_Cameras/([^/<]+)/([^/<]+)/([^/<]+)/)</loc>")
# Where the site keeps its documents and pictures.
HOSTS = {"global.uniview.com", "ubox-eu.oss-eu-central-1.aliyuncs.com"}


def downloads(page):
    """The Download tab's rows: (class, file name, address)."""
    out = []
    for cls, rest in re.findall(r"<TD>\s*(Datasheet|HD Image|Firmware)\s*</TD>(.*?)</TR>", page, re.S | re.I):
        m = re.search(r"downFile\(\s*'([^']+)'\s*,\s*'([^']+)'", rest)
        if m:
            out.append((cls, html.unescape(m.group(2)).strip(), html.unescape(m.group(1)).strip()))
    return out


def photo(page):
    """The first picture of the page's gallery."""
    m = re.search(r'class="bigs-container".*?<img[^>]*?src="([^"]+)"', page, re.S)
    return urllib.parse.urljoin(SITE, html.unescape(m.group(1))) if m else None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("out")
    ap.add_argument("--delay", type=float, default=0.5)
    args = ap.parse_args()
    cap = Capture(args.out, delay=args.delay, hosts=HOSTS)
    e, body = cap.get(SITE + "/sitemap.xml")
    if body is None:
        sys.exit(f"sitemap: {e.get('status')}")
    found = {p: (a, b, c) for p, a, b, c in PAGE.findall(body.decode("utf-8", "replace")) if b != "Security_Radar"}
    say(f"{len(found)} pages")
    failed, pages = [], []
    for path, (line, series, model) in sorted(found.items()):
        e, body = cap.get(SITE + path)
        if body is None:
            failed.append(f"{path}: {e.get('status')}")
            continue
        raw = body.decode("utf-8", "replace")
        p = {"url": SITE + path, "line": line, "series": series, "model": model, "file": e["file"],
             "photo": None, "sheets": [], "firmware": []}
        wanted = [("photo", None, photo(raw))]
        for cls, name, url in downloads(raw):
            if cls == "Datasheet":
                wanted.append(("sheet", name, url))
            elif cls == "Firmware":
                p["firmware"].append({"name": name, "url": url})
        for kind, name, url in wanted:
            if not url:
                continue
            if urllib.parse.urlsplit(url).hostname not in HOSTS:
                failed.append(f"{path}: {url} is on another host")
                continue
            f, data = cap.get(url)
            if data is None:
                failed.append(f"{url}: {f.get('status')}")
            elif kind == "photo":
                p["photo"] = {"url": url, "file": f["file"]}
            elif data.startswith(b"%PDF-"):
                p["sheets"].append({"url": url, "name": name, "file": f["file"]})
        pages.append(p)
    say(f"{len(pages)} pages, {sum(1 for p in pages if p['photo'])} photos, {sum(len(p['sheets']) for p in pages)} datasheets")
    if failed:
        for f in failed[:20]:
            say(f"  missing: {f}")
        sys.exit(f"{len(failed)} requests failed; capture.json not written (rerun: what was fetched is kept)")
    with open(os.path.join(args.out, "capture.json"), "w") as f:
        json.dump({"pages": pages}, f, ensure_ascii=False, indent=1, sort_keys=True)


if __name__ == "__main__":
    main()
