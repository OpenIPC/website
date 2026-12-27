"""Capture Tiandy's cameras from the product list of its partner shop.

  python3 tools/board-donors/tiandy.py ~/reports/boards-catalogue/donors/raw/tiandy

en.tiandy.com shows the list to a visitor without an account: a model with its
version, a short name and a photo. A product's own page, with its
specification, asks for a partner's sign-in, and nothing here asks for it.
Writes capture.json, {"products": [{model, name, photo: {url, file}}]}, only
when nothing failed; run again, it asks only for what is missing.
"""

import argparse
import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from capture import Capture  # noqa: E402

LIST = "https://partner.tiandy.com/front/api/front/pc/goods/list"
HOSTS = {"partner.tiandy.com", "partner-res.oss-ap-southeast-1.aliyuncs.com"}
# TC-C: fixed and zoom cameras; TC-H: pan-tilt ones. TC-R and the rest are
# recorders, monitors, lenses, modems and cards.
CAMERA = re.compile(r"TC-[CH]\d")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("out")
    ap.add_argument("--delay", type=float, default=0.4)
    args = ap.parse_args()
    cap = Capture(args.out, delay=args.delay, hosts=HOSTS)
    failed, goods, page, pages = [], {}, 1, 1
    while page <= pages:
        e, body = cap.post(LIST, {"page": page, "limit": 50, "firstCategoryId": "", "keyword": "", "searchPramList": [], "sortPramList": []})
        got = json.loads(body) if body else {}
        if got.get("code") != 200:
            sys.exit(f"page {page}: {e.get('status')} {got.get('code')} {got.get('message')}")
        pages, total = got["data"]["totalPage"], got["data"]["total"]
        goods.update((g["goodsId"], g) for g in got["data"]["list"])
        page += 1
    if len(goods) != total:
        sys.exit(f"{len(goods)} products of {total}: the list changed while it was read")
    products, broken = [], set()
    for g in sorted(goods.values(), key=lambda g: (g["model"] or "", g["goodsId"])):
        if not CAMERA.match(g["model"] or ""):
            continue
        p = {"model": g["model"], "name": g["showName"], "photo": None}
        # Some addresses hold another whole one after the store's: that is the
        # file's name there, and the inner address answers 404.
        if (src := g["showPic"]) and src not in broken:
            e, data = cap.get(src)
            if data is None:
                broken.add(src)
                failed.append(f"{src}: {e.get('status')} {e.get('error', '')}")
            else:
                p["photo"] = {"url": src, "file": e["file"]}
        products.append(p)
    if failed:
        sys.exit("\n".join(failed))
    with open(os.path.join(args.out, "capture.json"), "w") as f:
        json.dump({"products": products}, f, ensure_ascii=False, indent=1)
    print(f"{len(products)} products of {total}, {sum(1 for p in products if p['photo'])} with a photo", file=sys.stderr)


if __name__ == "__main__":
    main()
