"""Capture Vatilon's IP camera boards from its site.

  python vatilon.py <capture-dir>

Vatilon (Shenzhen Huatianlong, 深圳市华天龙电子有限公司; the catalogue's Huishi)
has its site on the builder SMTSEC's is on, so smtsec.py's reading of a listing
and of a page's script is used here. Its pages are Chinese only. Only the
network camera boards and the cloud camera modules are captured: the rest of
the site is analog and USB cameras, finished ones and accessories.

The site answers 429 to several requests at once, so it is asked for one page
every few seconds. Its files (/filedownload/<id>) are behind a CAPTCHA and are
not asked for.

What it keeps is as smtsec.py says: every response, logged with its sha256, and
capture.json. A capture with a failed request writes no capture.json.
"""

import argparse
import json
import os
import re
import sys

import smtsec
from capture import Capture, say

SITE = smtsec.SITE = "https://www.vatilon.com"
# The IP boards and cloud modules of the /cpzx sidebar.
CATEGORIES = [
    (400432, "网络摄像机 / 200万"), (400433, "网络摄像机 / 300万"), (400434, "网络摄像机 / 400万"),
    (400435, "网络摄像机 / 500万"), (1019764, "网络摄像机 / 600万"), (400436, "网络摄像机 / 800万"),
    (400457, "云摄像机模组 / 200万"), (823950, "云摄像机模组 / 300万"), (823951, "云摄像机模组 / 400万"),
    (823952, "云摄像机模组 / 500万"), (1020010, "云摄像机模组 / 600万"), (823953, "云摄像机模组 / 800万"),
]
PICTURES = re.compile(r"//(?:img\.wanwang\.xin|nwzimg\.wezhan\.cn)(/contents/sitefiles2038/10191702/images/\d+\.\w+)")


def pictures(page):
    """The page's pictures in its order: the gallery, the specification sheet
    and the drawing of the connectors, among the site's own."""
    return list(dict.fromkeys("https://img.wanwang.xin" + p for p in PICTURES.findall(page)))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("out")
    ap.add_argument("--delay", type=float, default=2.5)
    args = ap.parse_args()
    cap = Capture(args.out, delay=args.delay)
    failed, products = [], {}
    for cid, name in CATEGORIES:
        items = smtsec.listing(cap, cid, failed)
        say(f"{name}: {len(items)}")
        for i in items:
            products.setdefault(str(i["Id"]), {"name": i["Name"], "short": i["Short"], "updated": i["QTime"],
                                               "categories": []})["categories"].append(name)
    seen = {}
    for pid, p in products.items():
        e, body = cap.get(f"{SITE}/productinfo/{pid}.html")
        m = re.search(rb"https://img\.wanwang\.xin/[^'\"]*/productinfo/pc/\d+_zh-cn\.html\.Body\.js[^'\"]*", body or b"")
        if not m:
            failed.append(f"product {pid}: no script ({e.get('status')})")
            continue
        p["script"] = m[0].decode()
        cap.delay = 0.5  # the CDN
        e, body = cap.get(p["script"])
        if body is None:
            failed.append(f"{p['script']}: {e.get('status')}")
        else:
            p["pictures"] = pictures(smtsec.script_text(body))
            for u in p["pictures"]:
                seen.setdefault(u, set()).add(pid)
        cap.delay = args.delay
    # A picture on every page is the site's own (its logo, its QR code).
    site = {u for u, on in seen.items() if len(on) == len(products)}
    cap.delay = 0.5
    for p in products.values():
        p["pictures"] = [u for u in p.get("pictures", []) if u not in site]
        for u in p["pictures"]:
            e, body = cap.get(u)
            if body is None:
                failed.append(f"{u}: {e.get('status')}")
    say(f"{len(products)} products, {len(seen) - len(site)} pictures")
    if failed:
        for f in failed[:20]:
            say(f"  missing: {f}")
        sys.exit(f"{len(failed)} requests failed; capture.json not written (rerun: what was fetched is kept)")
    with open(os.path.join(args.out, "capture.json"), "w") as f:
        json.dump({"products": products}, f, ensure_ascii=False, indent=1, sort_keys=True)


if __name__ == "__main__":
    main()
