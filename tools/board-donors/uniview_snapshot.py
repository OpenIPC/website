"""Build the uniview snapshot: Uniview's network cameras.

  python3 tools/board-donors/uniview_snapshot.py \\
    ~/reports/boards-catalogue/donors/raw/uniview ~/reports/boards-catalogue/donors/snapshots/uniview-snapshot.tar \\
    [~/reports/boards-catalogue/donors/translate/uniview-dictionary.json]

Reads uniview.py's capture. One entry per product page, maker uniview, kind
camera:

- code: the first column of the page's specification table, the marking on a
  camera's label (IPC2122LB-AF28K-DL). The table's other columns, which are
  the same camera with another lens, and the page's own shorthand
  (IPC2122LB-AF28(40)K-DL, its brackets as hyphens) are aliases. A code names
  one entry: a page whose codes are all taken is left out;
- name, features and specifications as Uniview wrote them, a value that
  differs by lens given for each in the table's order; in Russian and Chinese
  from the dictionary where it has them;
- the photo, and the datasheets;
- links: the page.

The pages name no chip, so this names none.
"""

import argparse
import hashlib
import html
import io
import json
import os
import re
import sys
import tarfile

from PIL import Image

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from hikvision_snapshot import code_of, whole  # noqa: E402
from snapshot import Files  # noqa: E402

SOURCE = {"id": "uniview", "name": "Uniview", "url": "https://global.uniview.com/Products/Network_Cameras/",
          "note": "Uniview's network and PTZ cameras: the specifications, photos and datasheets of its product pages. They "
                  "name no chip, and being listed here says nothing about OpenIPC running on the camera (captured 2026)."}

SERIES = {"EasyBasic_Series": "EasyBasic Series", "EasyProject_Series": "EasyProject Series", "EasyStar_Series": "EasyStar Series",
          "Owlview": "Owlview Series", "Owlview_Plus": "Owlview Plus Series", "Owlview_PTZ": "Owlview PTZ Series",
          "PRIMEI_Series": "Prime I Series", "PRIMEII_Series": "Prime II Series", "PRIMEIII_Series": "Prime III Series",
          "PRIMEIV_Series": "Prime IV Series", "Alphaview_Series": "Alphaview Series", "ProBasic_Series": "ProBasic Series",
          "Easy_Series": "Easy Series PTZ", "Prime_Series": "Prime Series PTZ", "Pro_Series": "Pro Series PTZ",
          "Positioning_System": "Positioning System"}


def text(s):
    s = re.sub(r"<br\s*/?>", " ", s or "", flags=re.I)
    return " ".join(html.unescape(re.sub(r"<[^>]+>", " ", s)).replace("\xa0", " ").replace("\u200b", "").split())


def table_of(raw):
    """The specification table: its columns' models and its rows, a value that
    differs by column given for each in order; section headings and Uniview's
    own part number (one page has it) left out."""
    m = re.search(r"class=['\"]?tableProDetails['\"]?\s*>(.*?)</TABLE>", raw, re.S | re.I)
    if not m:
        return [], []
    models, rows, seen = [], [], set()
    for tr in re.findall(r"<TR[^>]*>(.*?)</TR>", m.group(1), re.S | re.I):
        cells = [(a, text(b)) for a, b in re.findall(r"<T[DH]([^>]*)>(.*?)</T[DH]>", tr, re.S | re.I)]
        if not cells:
            continue
        if not models and not rows and re.search(r"thead", cells[0][0], re.I) and len(cells) > 1:
            models = [t for _, t in cells[1:] if t]
            continue
        if len(cells) < 2:
            continue
        label, values = cells[0][1], list(dict.fromkeys(t for _, t in cells[1:] if t))
        if label and values and label not in seen and "BOM" not in label:
            seen.add(label)
            rows.append([label, " / ".join(values)])
    return models, rows


def page_of(raw):
    head = raw[raw.find('class="pdel'):]
    field = lambda cls: (re.search(rf'<div class="{cls}[^"]*"[^>]*>(.*?)(?:<div class=.kiconlist|</div>)', head, re.S) or [None, ""])[1]
    features = [re.sub(r"^[•·●\-–]\s*", "", text(x)) for x in re.split(r"<br\s*/?>|</p>|</li>", field("tit-16"), flags=re.I)]
    models, rows = table_of(raw)
    return {"title": text(field("tit-36")), "name": text(field("tit-18")), "features": [f for f in dict.fromkeys(features) if f],
            "models": models, "specs": rows}


def codes_of(page, model):
    """The page's codes, the one it is filed under first."""
    names = [x for m in page["models"] for x in re.split(r"[/,;]\s*|\s+", m) if re.match(r"[A-Z]{2,}\d", x)]
    return list(dict.fromkeys(c for c in map(code_of, [*names, page["title"], model]) if c))


def check():
    raw = ('<div class="pdel wr"><div class="tit-36" data-search="title">IPC2122LB-AF28(40)K-DL</div>'
           '<div class="tit-18 t2">2MP Camera</div><div class="tit-16 col-666">• One<BR>• Two<div class=\'kiconlist\'></div></div></div>'
           "<DIV class=tableProDetails><TABLE><TR><TD class=thead>&nbsp;</TD><TD class='thead' colspan='4'>IPC2122LB-AF28K-DL</TD>"
           "<TD class='thead' colspan='4'>IPC2122LB-AF40K-DL</TD></TR><TR><TD class=thead colspan=9>Lens<B></B></TD></TR>"
           "<TR><TD>Focal Length</TD><TD colSpan=4>2.8 mm</TD><TD colSpan=4>4.0 mm</TD></TR>"
           "<TR><TD>Iris</TD><TD colspan=8>F1.6</TD></TR></TABLE>")
    page = page_of(raw)
    want = {"title": "IPC2122LB-AF28(40)K-DL", "name": "2MP Camera", "features": ["One", "Two"],
            "models": ["IPC2122LB-AF28K-DL", "IPC2122LB-AF40K-DL"], "specs": [["Focal Length", "2.8 mm / 4.0 mm"], ["Iris", "F1.6"]]}
    if page != want:
        sys.exit(f"the page reads as {page}")
    codes = codes_of(page, "IPC2122LB-AF28K-DL")
    if codes != ["IPC2122LB-AF28K-DL", "IPC2122LB-AF40K-DL", "IPC2122LB-AF28-40-K-DL"]:
        sys.exit(f"the page's codes read as {codes}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cap")
    ap.add_argument("out")
    ap.add_argument("dictionary", nargs="?")
    args = ap.parse_args()
    check()
    dic = json.load(open(args.dictionary)) if args.dictionary else {}

    def tr(s, lang):
        return (dic.get(s) or {}).get(lang)

    with open(os.path.join(args.cap, "capture.json")) as f:
        pages = json.load(f)["pages"]
    files = Files(args.cap)
    models, taken, untranslated, unread, twice, broken = {}, set(), {}, [], [], []
    for p in pages:
        with open(os.path.join(args.cap, p["file"]), encoding="utf-8", errors="replace") as f:
            page = page_of(f.read())
        codes = codes_of(page, p["model"])
        if not codes or not page["specs"]:
            unread.append(p["url"])
            continue
        mine = [c for c in codes if c not in taken]
        if codes[0] in taken:
            twice.append(p["url"])
            continue
        taken.update(mine)
        code = mine[0]
        series = SERIES[p["series"]]
        rows = [["Series", series], *page["specs"]]
        texts = {"en": {k: v for k, v in (("name", page["name"]), ("features", "\n".join(page["features"]))) if v}}
        specs = {"en": rows}
        for lang in ("ru", "zh"):
            t = {}
            if tr(page["name"], lang):
                t["name"] = tr(page["name"], lang)
            fl = [tr(x, lang) for x in page["features"]]
            if fl and all(fl):
                t["features"] = "\n".join(fl)
            if t:
                texts[lang] = t
            specs[lang] = [[tr(a, lang) or a, tr(b, lang) or b] for a, b in rows]
        for kind, ss in (("name", [page["name"]]), ("feature", page["features"]), ("label", [a for a, _ in rows]), ("value", [b for _, b in rows])):
            for s in ss:
                if s and not (tr(s, "ru") and tr(s, "zh")):
                    k = untranslated.setdefault(s, [kind, 0])
                    k[1] += 1
        used, fl = set(), []
        ph = p["photo"]
        if ph and not whole(os.path.join(args.cap, ph["file"])):
            broken.append(ph["url"])
        elif ph:
            with Image.open(os.path.join(args.cap, ph["file"])) as im:
                ext = {"PNG": ".png", "JPEG": ".jpg", "WEBP": ".webp"}[im.format]
            n, pth = files.add(ph["file"], f"{code}-photo{ext}", used)
            fl.append({"kind": "photo_front", "name": n, "path": pth})
        for sh in {s["file"]: s for s in p["sheets"]}.values():
            n, pth = files.add(sh["file"], sh["name"], used)
            fl.append({"kind": "document", "name": n, "path": pth})
        models[code] = {"maker": "uniview", "code": code, "aliases": mine[1:], "category": series, "kind": "camera", "texts": texts,
                        "original": ["en"], "translated_from": "en", "specs": specs, "tags": [],
                        "links": [{"kind": "vendor_page", "label": "uniview.com", "url": p["url"]}], "files": fl}
    models = dict(sorted(models.items()))

    manifest = {"source": dict(SOURCE), "models": list(models.values())}
    raw = json.dumps(manifest, ensure_ascii=False, indent=1, sort_keys=True).encode()
    manifest["source"]["ref"] = "sha256:" + hashlib.sha256(raw).hexdigest()[:16]
    raw = json.dumps(manifest, ensure_ascii=False, indent=1, sort_keys=True).encode()
    with tarfile.open(args.out, "w", format=tarfile.PAX_FORMAT) as t:
        def put(name, data):
            ti = tarfile.TarInfo(name)
            ti.size, ti.mtime, ti.mode, ti.uid, ti.gid, ti.uname, ti.gname = len(data), 0, 0o644, 0, 0, "", ""
            t.addfile(ti, io.BytesIO(data))
        put("manifest.json", raw)
        for path in sorted(files.out):
            with open(files.out[path], "rb") as f:
                put(path, f.read())
    with open(args.out, "rb") as f:
        sum_ = hashlib.file_digest(f, "sha256").hexdigest()
    with open(args.out + ".untranslated.json", "w") as f:
        json.dump(untranslated, f, ensure_ascii=False, indent=1)
    have = lambda kind: sum(1 for m in models.values() if any(f["kind"] == kind for f in m["files"]))
    print(f"uniview: {len(models)} cameras, {have('photo_front')} with a photo, {have('document')} with a datasheet, "
          f"{len(broken)} photos cut short, {len(files.out)} files, {os.path.getsize(args.out) >> 20} MB, "
          f"{len(untranslated)} strings untranslated; sha256 {sum_}", file=sys.stderr)
    for what, urls in (("already listed", twice), ("not read", unread)):
        for u in urls:
            print(f"  {what}: {u}", file=sys.stderr)


if __name__ == "__main__":
    main()
