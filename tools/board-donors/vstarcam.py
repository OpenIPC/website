"""Capture VStarcam's cameras (vstarcam.cn).

  python3 tools/board-donors/vstarcam.py ~/reports/boards-catalogue/donors/raw/vstarcam

The site's sitemaps list its product pages by section. For each page: the HTML
and the picture it names as its own (og:image). The long advertising pictures
in the page are not fetched. Writes capture.json, {"pages": [{url, section,
file, photo: {url, file}}]}, only when nothing failed; run again, it asks only
for what is missing. vstarcam.cn's robots.txt allows this; vstarcam.com's does
not, and nothing here asks it.
"""

import argparse
import html
import json
import os
import re
import sys
import urllib.parse

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from capture import Capture  # noqa: E402

SITE = "https://www.vstarcam.cn"
HOSTS = {"www.vstarcam.cn", "vstarcam.cn"}
SECTIONS = {"security-camera", "4g-camera", "battery-camera", "multi-lens-camera", "select-center"}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("out")
    ap.add_argument("--delay", type=float, default=0.4)
    args = ap.parse_args()
    cap = Capture(args.out, delay=args.delay, hosts=HOSTS)
    failed, pages = [], []

    def get(url):
        e, body = cap.get(url)
        if body is None:
            failed.append(f"{url}: {e.get('status')} {e.get('error', '')}")
        return e, (body or b"").decode("utf-8", "replace")

    locs = lambda s: [html.unescape(u) for u in re.findall(r"<loc>\s*([^<\s]+)", s)]
    listed = sorted({u for m in locs(get(SITE + "/sitemap_index.xml")[1]) if "/post-sitemap" in m for u in locs(get(m)[1])})
    for url in listed:
        parts = urllib.parse.urlsplit(url)
        section = parts.path.split("/")[1]
        if parts.hostname not in HOSTS or section not in SECTIONS or not re.search(r"/\d+\.html$", parts.path):
            continue
        e, body = get(url)
        if not body:
            continue
        page = {"url": url, "section": section, "file": e["file"], "photo": None}
        m = re.search(r'property="og:image" content="([^"]+)"', body)
        src = html.unescape(m[1]) if m else ""
        # A page without its own picture names the site's logo.
        if src and urllib.parse.urlsplit(src).hostname in HOSTS and "/logo" not in src:
            f, data = get(src)
            if data:
                page["photo"] = {"url": src, "file": f["file"]}
        pages.append(page)
    if failed or not pages:
        sys.exit("\n".join(failed or ["no pages"]))
    with open(os.path.join(args.out, "capture.json"), "w") as f:
        json.dump({"pages": pages}, f, ensure_ascii=False, indent=1)
    print(f"{len(pages)} pages, {sum(1 for p in pages if p['photo'])} photos", file=sys.stderr)


if __name__ == "__main__":
    main()
