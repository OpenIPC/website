"""Build the tiandy snapshot: the cameras Tiandy's partner shop lists.

  python3 tools/board-donors/tiandy_snapshot.py \\
    ~/reports/boards-catalogue/donors/raw/tiandy ~/reports/boards-catalogue/donors/snapshots/tiandy-snapshot.tar

Reads tiandy.py's capture. One entry per model (TC-C32XN), maker tiandy, kind
camera. The shop lists a model by version (TC-C32XN 3ERA-28, or TC-C35US
Spec:I8/A/E/Y/M/2.7-13.5mm/V4.0), and versions can be different hardware, a
different chip included, so an entry names every version, each under what the
shop calls it, its photos carry the version they are of, and its description
says the chip can differ.

The list names no chip and no sensor, so this names none. AK, SK and LK, which
the shop files cameras under, are not chips as far as it says, and are left
out.
"""

import argparse
import collections
import hashlib
import io
import json
import os
import re
import sys
import tarfile

from PIL import Image

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from snapshot import Files  # noqa: E402

SOURCE = {"id": "tiandy", "name": "Tiandy", "url": "https://en.tiandy.com/product/product_list",
          "note": "Tiandy's cameras as its partner shop lists them: the versions of each and photos. The list names no chip, "
                  "and versions of one model can differ in it; being listed here says nothing about OpenIPC running on the camera (captured 2026)."}

HAN = re.compile(r"[\u3400-\u9fff]")
# What a camera is, the last of these its name has: (English, Russian, Chinese).
KINDS = [
    (r"Bullet", ("bullet camera", "цилиндрическая камера", "枪型摄像机")),
    (r"Turret", ("turret camera", "купольная камера (turret)", "半球型摄像机（turret）")),
    (r"Dome", ("dome camera", "купольная камера", "半球型摄像机")),
    (r"Omni", ("omni camera", "камера Omni", "Omni 摄像机")),
    (r"Fisheye", ("fisheye camera", "камера «рыбий глаз»", "鱼眼摄像机")),
    (r"Panoramic", ("panoramic camera", "панорамная камера", "全景摄像机")),
    (r"\bPT\b", ("pan-tilt camera", "поворотная камера", "云台摄像机")),
    (r"PTZ", ("PTZ camera", "поворотная камера с зумом", "云台变焦摄像机")),
]
OTHER = ("camera", "камера", "摄像机")
TRAITS = [
    (r"\bFixed\b", ("fixed lens", "фиксированный объектив", "定焦")),
    (r"\bMotorized\b", ("motorized lens", "моторизованный объектив", "电动变焦")),
    (r"\b(\d+)X\b", (r"\1x zoom", r"зум \1×", r"\1倍变焦")),
    (r"Super Starlight", ("Super Starlight", "Super Starlight", "超星光")),
    (r"(?<!Super )Starlight", ("Starlight", "Starlight", "星光")),
    (r"Color Maker", ("Color Maker", "Color Maker", "Color Maker")),
    (r"Polar Day", ("Polar Day", "Polar Day", "Polar Day")),
    (r"\bIR\b", ("IR light", "ИК-подсветка", "红外补光")),
    (r"\bLaser\b", ("laser light", "лазерная подсветка", "激光补光")),
    (r"\bThermal\b", ("thermal", "тепловизор", "热成像")),
    (r"\bLPR\b", ("licence plate recognition", "распознавание номеров", "车牌识别")),
    (r"\bAEW\b", ("AEW", "AEW", "AEW")),
    (r"Wi-Fi", ("Wi-Fi", "Wi-Fi", "Wi-Fi")),
    (r"\b4G\b", ("4G", "4G", "4G")),
]
LANGS = ("en", "ru", "zh")
# On every camera's page: the source's note is not shown there, and an owner's
# report can have named the chip of one version.
CHIPS = ("Versions of this model can have different chips, and Tiandy's list does not say which. Check the chip in your camera before installing firmware.",
         "У версий этой модели могут быть разные чипы, и в списке Tiandy они не указаны. Перед установкой прошивки проверьте чип в своей камере.",
         "该型号的不同版本可能采用不同芯片，天地伟业的列表未注明。安装固件前，请先确认您摄像机中的芯片。")
VERSIONS = ("Versions", "Версии", "版本")


def split_model(m):
    """'TC-C32XN 3ERA-28' -> (code, version)."""
    code, _, version = " ".join(m.split()).partition(" ")
    return code, re.sub(r"\(.*?[\u3400-\u9fff].*?\)|\(T.rkiye\)", "", re.sub(r"^Spec:\s*", "", version)).strip(" -")


def traits_of(name, i):
    out = []
    if m := re.search(r"\b(\d+)MP\b", name):
        out.append(m[1] + " " + ("MP", "Мп", "MP")[i])
    for pat, words in TRAITS:
        if m := re.search(pat, name):
            out.append(m.expand(words[i]))
    return ", ".join(out)


def name_of(names, i):
    """The model's name: what its versions are, and their resolution where
    every version that says one says the same."""
    said = " ".join(n for n in names if n)
    kind = OTHER
    for pat, words in KINDS:
        if re.search(pat, said):
            kind = words
    mp = set(re.findall(r"\b(\d+)MP\b", said))
    k = kind[i]
    if len(mp) == 1:
        return [f"{min(mp)} MP {k}", f"{k[0].upper()}{k[1:]}, {min(mp)} Мп", f"{min(mp)} MP {k}"][i]
    return k[0].upper() + k[1:]


def entry_of(cap, code, products, files):
    names = [p["name"] or "" for p in products]
    groups = collections.defaultdict(list)
    for p in products:
        groups[p["name"] if traits_of(p["name"] or "", 0) else ""].append(split_model(p["model"])[1] or code)
    specs = {l: [] for l in LANGS}
    for i, l in enumerate(LANGS):
        for n in sorted(groups):
            t = traits_of(n, i)
            specs[l].append([VERSIONS[i] + (f": {t}" if t else ""), ", ".join(dict.fromkeys(groups[n]))])
    category = "IP Camera" if code[3] == "C" else "PTZ Camera" if any("PTZ" in n for n in names) else "Pan-Tilt Camera"
    entry = {"maker": "tiandy", "code": code, "aliases": [], "kind": "camera", "category": category,
             "texts": {l: {"name": name_of(names, i), "description": CHIPS[i]} for i, l in enumerate(LANGS)}, "original": ["en"], "translated_from": "en",
             "specs": specs, "tags": [],
             "links": [{"kind": "vendor_page", "label": "en.tiandy.com", "url": f"https://en.tiandy.com/product/product_list?keyword={code}"}], "files": []}
    seen, used = set(), set()
    for p in products:
        if not p["photo"] or p["photo"]["file"] in seen:
            continue
        seen.add(p["photo"]["file"])
        with Image.open(os.path.join(cap, p["photo"]["file"])) as im:
            im.load()
            ext = {"JPEG": ".jpg", "PNG": ".png", "WEBP": ".webp"}[im.format]
        n, path = files.add(p["photo"]["file"], f"{code}-{split_model(p['model'])[1] or 'photo'}{ext}", used)
        entry["files"].append({"kind": "photo_other" if entry["files"] else "photo_front", "name": n, "path": path})
    return entry


def check():
    for m, want in {"TC-C32XN 3ERA-28": ("TC-C32XN", "3ERA-28"), "TC-C320N Spec:AK/I3W/E/2.8mm/VJO2.0": ("TC-C320N", "AK/I3W/E/2.8mm/VJO2.0"),
                    "TC-H348M": ("TC-H348M", "")}.items():
        if split_model(m) != want:
            sys.exit(f"{m} reads as {split_model(m)}")
    for names, want in {("2MP Fixed Color Maker Turret Camera", "Turret Camera"): ["2 MP turret camera", "Купольная камера (turret), 2 Мп"],
                        ("4MP 25X IR PTZ Camera", "PTZ Camera"): ["4 MP PTZ camera", "Поворотная камера с зумом, 4 Мп"],
                        ("PT Camera",): ["Pan-tilt camera", "Поворотная камера"]}.items():
        if [name_of(names, 0), name_of(names, 1)] != want:
            sys.exit(f"{names} is {[name_of(names, 0), name_of(names, 1)]}")
    if (t := traits_of("2MP Super Starlight Motorized IR Bullet Camera", 0)) != "2 MP, motorized lens, Super Starlight, IR light":
        sys.exit(t)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cap")
    ap.add_argument("out")
    args = ap.parse_args()
    check()
    with open(os.path.join(args.cap, "capture.json")) as f:
        products = json.load(f)["products"]
    by = collections.defaultdict(list)
    for p in products:
        by[split_model(p["model"])[0]].append(p)
    files = Files(args.cap)
    models = [entry_of(args.cap, c, by[c], files) for c in sorted(by)]
    if bad := [m["code"] for m in models if not re.fullmatch(r"TC-[A-Z0-9]+", m["code"])]:
        sys.exit(f"not codes: {bad}")
    if left := [x for m in models for l in ("en", "ru") for r in m["specs"][l] for x in r if HAN.search(x)]:
        sys.exit("Chinese in English or Russian:\n  " + "\n  ".join(left))

    manifest = {"source": dict(SOURCE), "models": models}
    raw = json.dumps(manifest, ensure_ascii=False, indent=1, sort_keys=True).encode()
    manifest["source"]["ref"] = "sha256:" + hashlib.sha256(raw).hexdigest()[:16]
    raw = json.dumps(manifest, ensure_ascii=False, indent=1, sort_keys=True).encode()
    with tarfile.open(args.out, "w", format=tarfile.PAX_FORMAT) as t:
        def put(name, data):
            ti = tarfile.TarInfo(name)
            ti.size, ti.mtime, ti.mode = len(data), 0, 0o644
            t.addfile(ti, io.BytesIO(data))
        put("manifest.json", raw)
        for path in sorted(files.out):
            with open(files.out[path], "rb") as f:
                put(path, f.read())
    with open(args.out, "rb") as f:
        sum_ = hashlib.file_digest(f, "sha256").hexdigest()
    print(f"tiandy: {len(models)} cameras in {len(products)} versions, {sum(bool(m['files']) for m in models)} with a photo, "
          f"{len(files.out)} photos; sha256 {sum_}", file=sys.stderr)


if __name__ == "__main__":
    main()
