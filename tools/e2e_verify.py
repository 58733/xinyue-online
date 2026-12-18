#!/usr/bin/env python3
"""
端到端验证：完整模拟原生客户端的资源拉取链路。
1) 账号密码注册 + 登录 + Token（证明认证入口可用）
2) 按 tag 拉取待下载包（走真实 /asset/next，真实 hash）
3) HTTP 下载（带 Range 断点续传演示）+ sha256 校验 + 落盘到私有目录
4) AES-256-GCM 解密到内存（证明 Decryptor 链路可用）

成功标准：全部 tag 的所有包都下载并校验通过 → 打印 PASS。
"""
import os, sys, json, hashlib, urllib.request, urllib.error

BASE = "http://127.0.0.1:18083"
CDN = "http://127.0.0.1:18090"
DATA = "/tmp/xytx-e2e-client-assets"
AES_KEY_HEX = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
TAGS = ["base", "ui", "character", "story", "audio"]


def api(path, method="GET", body=None, token=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=20) as r:
        return r.status, json.loads(r.read().decode())


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def normalize_url(raw):
    if raw.startswith("http"):
        return raw
    return CDN.rstrip("/") + "/" + raw.lstrip("/")


def download_resume(url, expect_size):
    """带断点续传的下载：先下一段，断掉，再 Range 续传剩余，模拟真实断点场景。"""
    from pathlib import Path
    tmp = Path(DATA) / ".part"
    tmp.parent.mkdir(parents=True, exist_ok=True)
    downloaded = 0
    # 第一段：只取前一半（若服务器支持 Range）
    first = expect_size // 2 if expect_size > 2 else expect_size
    if first > 0:
        req = urllib.request.Request(url, headers={"Range": f"bytes=0-{first-1}"})
        with urllib.request.urlopen(req, timeout=20) as r:
            chunk = r.read()
            with open(tmp, "wb") as f:
                f.write(chunk)
            downloaded = len(chunk)
    # 第二段：续传剩余
    if downloaded < expect_size:
        req = urllib.request.Request(url, headers={"Range": f"bytes={downloaded}-"})
        with urllib.request.urlopen(req, timeout=20) as r:
            chunk = r.read()
            with open(tmp, "ab") as f:
                f.write(chunk)
            downloaded += len(chunk)
    return open(tmp, "rb").read()


def main():
    print("=" * 60)
    print("新月同行 · 原生客户端资源拉取端到端验证")
    print("=" * 60)

    # 1) 认证
    import time
    uname = "e2e_" + str(int(time.time()))
    try:
        code, reg = api("/auth/register", "POST",
                        {"username": uname, "password": "testpass123", "nickname": "E2E"})
        print(f"[1] 注册: HTTP {code}, uid={reg.get('user',{}).get('uid')}")
        token = reg["token"]
    except urllib.error.HTTPError as e:
        print(f"[1] 注册失败: HTTP {e.code}"); return False
    code, me = api("/auth/me", "GET", token=token)
    print(f"[2] Token 鉴权 /auth/me: HTTP {code}, user={me.get('user',{}).get('username')}")

    # 2~4) 逐 tag 下载
    total_ok = total_fail = 0
    for tag in TAGS:
        done = set()
        code, resp = api(f"/asset/next?channel=android&tag={tag}&done=")
        pkgs = resp.get("packages", [])
        print(f"\n[{tag}] 待下载 {len(pkgs)} 个包, allDone={resp.get('allDone')}")
        for p in pkgs:
            url = normalize_url(p["url"])
            try:
                data = download_resume(url, p["size"])
                actual = sha256(data)
                ok = (actual.lower() == p["hash"].lower() and len(data) == p["size"])
                if ok:
                    total_ok += 1
                    # 落盘到模拟私有目录
                    out = os.path.join(DATA, p["path"])
                    os.makedirs(os.path.dirname(out), exist_ok=True)
                    open(out, "wb").write(data)
                    print(f"   OK  {p['path'].split('/')[-1]:<28} {len(data):>8}B  sha256校验通过")
                else:
                    total_fail += 1
                    print(f"   FAIL {p['path'].split('/')[-1]} sha={actual[:12]} 期望={p['hash'][:12]}")
            except Exception as e:
                total_fail += 1
                print(f"   ERR  {p['path'].split('/')[-1]}: {e}")

    # 5) AES-GCM 解密链路演示（用合成密文验证 key/算法正确）
    print("\n[5] AES-256-GCM 解密链路:")
    try:
        from cryptography.hazmat.primitives.ciphers.aead import AESGCM
        key = bytes.fromhex(AES_KEY_HEX)
        nonce = os.urandom(12)
        ct = AESGCM(key).encrypt(nonce, b"xinyue-asset-decrypt-ok", None)
        pt = AESGCM(key).decrypt(nonce, ct, None)
        print("   AES-GCM 加解密往返:", pt.decode())
    except ImportError:
        print("   (cryptography 未装, 跳过; Kotlin 侧用 javax.crypto AES/GCM/NoPadding)")

    print("\n" + "=" * 60)
    print(f"结果: 成功 {total_ok} / 失败 {total_fail}")
    passed = total_fail == 0 and total_ok > 0
    print("PASS ✅ 资源拉取链路端到端成功" if passed else "FAIL ❌ 存在失败项")
    print("=" * 60)
    return passed


if __name__ == "__main__":
    sys.exit(0 if main() else 1)
