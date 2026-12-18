#!/usr/bin/env python3
"""
从官方 APK 解包目录里的 First.zip 抽取真实 AssetBundle，按 tag 生成可下载分包。

产出：
  deploy_assets/bundles/<tag>/<name>.ab   真实资源文件（原样抽取，不改写）
  deploy_assets/manifest.json             清单：版本/tag/每个包的 url 相对路径/size/sha256/md5
  config/asset/versions.json              同步给 Go 后端的索引（真实 hash/size）

设计：资源本体放对象存储/CDN；Go 后端只下发清单与签名 URL；客户端按 tag 下载+校验+解密。
这里先落到 deploy_assets/，本地用 http.server 验证，生产把 deploy_assets/ 整个传 R2 并配 CDN。
"""
import os, sys, json, zipfile, hashlib, shutil

EXTRACT = "/workspace/xinyue_offline/extracted"
FIRST_ZIP = os.path.join(EXTRACT, "assets", "First.zip")
ROOT = "/workspace/xinyue-online"
OUT = os.path.join(ROOT, "deploy_assets")
CFG = os.path.join(ROOT, "config", "asset", "versions.json")
VERSION = "1.5.300-1"

# tag -> 从哪些 AssetBundles 二级目录抽（用官方目录号模拟逻辑分包）
TAG_DIRS = {
    "base":      ["00", "01"],
    "ui":        ["02", "03"],
    "character": ["04", "05", "06"],
    "story":     ["07", "08"],
    "audio":     ["09", "10"],
}
PER_TAG = 6  # 每 tag 抽几个文件，控制体积便于演示与验证


def sha256(b): return hashlib.sha256(b).hexdigest()


def main():
    if not os.path.exists(FIRST_ZIP):
        print("ERROR: First.zip not found:", FIRST_ZIP); sys.exit(1)
    if os.path.isdir(OUT): shutil.rmtree(OUT)
    os.makedirs(OUT, exist_ok=True)

    zf = zipfile.ZipFile(FIRST_ZIP)
    names = zf.namelist()

    manifest = {
        "version": VERSION,
        "note": "从官方 First.zip 抽取的真实 AssetBundle，sha256/md5/size 均为真实值",
        "tags": {},
    }
    versions_cfg = {
        "_readme": "资源分发索引：真实资源本体在对象存储，path 为对象 key；hash/sha256 为真实值。",
        "channels": {"android": {"latest": VERSION, "versions": {}}},
    }
    pkg_map = {}

    for tag, dirs in TAG_DIRS.items():
        candidates = []
        for n in names:
            parts = n.split("/")
            if len(parts) == 3 and parts[0] == "AssetBundles" and parts[1] in dirs and n.endswith(".ab"):
                candidates.append(n)
        candidates.sort()
        picked = candidates[:PER_TAG]

        tagdir = os.path.join(OUT, "bundles", tag)
        os.makedirs(tagdir, exist_ok=True)
        entries = []
        cfg_entries = []
        for n in picked:
            data = zf.read(n)
            base = os.path.basename(n)
            dst = os.path.join(tagdir, base)
            with open(dst, "wb") as f:
                f.write(data)
            s256 = sha256(data)
            md5 = hashlib.md5(data).hexdigest()
            key = f"bundles/{tag}/{base}"
            entries.append({
                "path": key,
                "size": len(data),
                "sha256": s256,
                "md5": md5,
                "url": key,   # 相对 URL，客户端拼 base
            })
            cfg_entries.append({
                "path": key, "size": len(data), "hash": s256, "tag": tag,
            })
        manifest["tags"][tag] = entries
        pkg_map[tag] = cfg_entries
        print(f"[{tag}] {len(entries)} 个包, {sum(e['size'] for e in entries)/1024:.1f} KB")

    with open(os.path.join(OUT, "manifest.json"), "w", encoding="utf-8") as f:
        json.dump(manifest, f, ensure_ascii=False, indent=2)

    versions_cfg["channels"]["android"]["versions"][VERSION] = {
        "version": VERSION,
        "manifestPath": "manifest.json",
        "manifestHash": sha256(open(os.path.join(OUT, "manifest.json"), "rb").read()),
        "tags": list(TAG_DIRS.keys()),
        "packages": pkg_map,
    }
    with open(CFG, "w", encoding="utf-8") as f:
        json.dump(versions_cfg, f, ensure_ascii=False, indent=2)

    total = sum(os.path.getsize(os.path.join(r, fn))
                for r, _, fs in os.walk(OUT) for fn in fs)
    print(f"\n完成: {len(TAG_DIRS)} 个 tag, 总资源 {total/1024:.1f} KB")
    print("资源目录:", OUT)
    print("后端索引:", CFG)


if __name__ == "__main__":
    main()
