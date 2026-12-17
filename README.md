# 新月同行 · 联机版服务端 (xinyue-online)

把停服游戏《新月同行》的**离线单机版**（别人 AI 逆向出来的 `libmockgo.so` 一体包）里的
mock 服务端，用**纯 Go 在 linux/amd64 上原生重建**，使其能部署到 Railway 等云平台，
为将来「安卓原生客户端连公网服务器 + 管理网站」打地基。

> 本项目仅用于游戏保存（game preservation）与个人学习研究。请勿公开运营、收费或分发原游戏素材。

## 为什么不用原生的 libmockgo.so？

从 APK 里解出的 `libmockgo.so` 是 **Go 1.23 编译、Android arm64 的 c-shared 库**
（`MockStart/MockStop/MockReset` 三个 JNI 导出），而 Railway 跑的是 **linux/amd64 容器**，
架构与调用方式都不兼容。但它的全部业务配置都是**明文 JSON**，回包协议也已完全解析：

```
回包外壳 = { tag1 = "RESP_OK", tag2 = 业务pb }
wire: 0a 07 52 45 53 50 5f 4f 4b 12 <len> <params>
```

因此直接用 Go 标准库重建协议外壳 + 读取原配置，比逆向/交叉编译 so 更干净、可控、可扩展。

## 目录结构

```
cmd/server/main.go          启动入口
internal/proto/proto.go     protobuf 外壳编解码 + 回包组装
internal/game/server.go     游戏 HTTP 服务：按 funcName 命中回包模板、热重载
internal/state/store.go     存档层抽象（单机 -> 多账号的插口）
internal/admin/admin.go     管理后台 API（管理网站的插口）
config/mockcfg/             从客户端提取的明文配置（45 个 JSON + TLS 证书）
Dockerfile                  linux/amd64 多阶段构建
```

## 本地运行

```bash
go run ./cmd/server
# 游戏服 http://:8080   管理台 http://:8080/admin
GAME_ADDR=:9000 ADMIN_ADDR=:9100 go run ./cmd/server   # 管理台独立端口
```

验证：
```bash
curl localhost:8080/healthz
curl localhost:8080/admin/stats
curl "localhost:8080/admin/reply?func=LoginMsgReq"
# 直接命中模板（funcName 放在 path/query/header/body 均可）：
curl -X POST localhost:8080/LoginMsgReq --data 'echo'
```

## 部署到 Railway

Dockerfile 已就绪，Railway 会自动识别。需设置：

| 变量 | 值 | 说明 |
|---|---|---|
| `PORT` | Railway 自动注入 | 游戏服监听端口 |
| `MOCKCFG_DIR` | `/app/config/mockcfg` | 配置目录（Dockerfile 已设默认） |
| `DATA_DIR` | `/app/data` | 存档目录（建议挂 Volume 持久化） |
| `TLS_CERT` / `TLS_KEY` | 留空 | 走平台 TLS 终止即可 |

## 资源下载子系统（组件分工）

客户端「边玩边下」的资源体系按下面分工，服务端**只做 Go 那一行**，不越界：

| 组件 | 职责 | 明确不做 |
|---|---|---|
| **YooAsset** | 资源分包、清单解析、边玩边下、断点续传、依赖管理 | 不自己写下载队列和文件校验 |
| **自定义 Decryptor (AES)** | 磁盘上始终密文，加载时在内存/流中解密 | 不在 C# 侧硬编码明文密钥 |
| **Go 后端**（本仓库 `internal/asset`） | 下发版本清单、生成短时效签名下载 URL、按 Tag 返回"下一步该下什么" | 不托管大文件本体（放 R2/对象存储） |
| **OkDownload** | 仅当 YooAsset 内置下载器不满足 Android 原生层需求时，作底层执行器注入 | 不和 YooAsset 下载队列并行跑两套 |

服务端接口：

```
GET  /asset/manifest?channel=android&version=   # 版本清单 + 签名后的 manifestUrl
GET  /asset/next?channel=&version=&tag=&done=h1,h2  # 按Tag返回待下载包(签名URL)，客户端已完成的hash过滤
GET  /asset/channels                             # 渠道概览
GET  /asset/key          [X-Asset-Token]          # 运行时下发AES密钥（禁止写入客户端源码）
POST /asset/reload       [X-Asset-Token]          # 热更新版本清单
```

环境变量：

| 变量 | 说明 |
|---|---|
| `ASSET_CONFIG_DIR` | 资源元数据目录（默认 `./config/asset`） |
| `ASSET_SIGN_SECRET` | 短时效签名密钥（生产必填） |
| `ASSET_CDN_BASE` | 对象存储公网域名（如 R2 自定义域） |
| `ASSET_AES_KEY` | 资源包 AES 密钥（hex，服务端持有） |
| `ASSET_API_TOKEN` | `/asset/key`、`/asset/reload` 鉴权 token |
| `R2_ENDPOINT`/`R2_BUCKET`/`R2_ACCESS_KEY`/`R2_SECRET_KEY` | 配了则用 AWS SigV4 预签名直连 R2，服务端不转发字节 |

`config/asset/versions.json` 只描述"资源在对象存储的哪个 key、大小、hash、属于哪个 Tag"，**不含资源本体**。
构建侧用 YooAsset 打出清单与 `.bundle` 后上传 R2，再更新此文件即可。

## 管理网站插口（下一步）

`/admin/*` 已提供只读 JSON API：健康、统计、账号、模板列表、配置查看、回包预览、请求日志、`/admin/reload`。
将来管理员网站前端直接消费这些接口，并在此补齐：

- 鉴权（token/会话）—— `admin.wrap` 中已留 TODO
- 写操作（创建/封禁账号、编辑存档）—— `/admin/accounts` 已留 TODO
- 数据库：`state.Store` 接口替换为 Postgres/Neon/PocketBase
- 多账号隔离与并发：`state.Store` 已抽象 SaveAccount/UpsertProgress

## 安卓原生客户端（后续，不是壳 APK）

最终目标不是套壳，而是改**原版客户端**：把 `libmockgo.so` 里写死的 `127.0.0.1` 地址改为公网域名、
禁用本地 mock 自启，重签名打包成原生 APK。此仓库先做服务端部分（思路图里"先把前面那部分做好"）。

## 实现状态

- [x] protobuf 外壳编解码、按模板回包
- [x] 明文配置加载 + 热重载
- [x] 管理后台只读 API + 请求日志
- [x] 存档层抽象（多账号插口）
- [x] Dockerfile / Railway 部署就绪
- [ ] funcName 精确解析（需真机抓请求体联调）
- [ ] 活动/小游戏缺失接口补齐
- [ ] 管理网站前端 + 鉴权 + 数据库
- [ ] 安卓原生客户端改造（改地址 + 重签名）
