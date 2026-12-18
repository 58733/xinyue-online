# 部署与验证状态（2026-12-17）

## 线上地址
- 服务域名：https://xinyue-server-production.up.railway.app
- 健康检查：/healthz → 200 `{"status":"ok"}`
- 管理统计：/admin/stats
- 资源清单：/asset/manifest?channel=android
- 按Tag调度：/asset/next?channel=android&tag=base&done=<hash列表>

## Railway 资源
- 工作区 token：有效（rlwy_wksp_...）
- 项目：xinyue-online（id e20f925c-1090-4914-88bf-b05039fbc2bf）
- 已删除旧项目：banker-companion（银行家伴侣）
- 服务：xinyue-server（id 6ac2cef2-dd5b-4193-86d5-7b2dc54d235b），源码连 GitHub master 分支，自动部署
- 最新部署：SUCCESS
- 域名：xinyue-server-production.up.railway.app

## GitHub
- 仓库：https://github.com/58733/xinyue-online （public，便于 Railway 免 GitHub App 拉取）
- 分支：master

## 线上实测结果
| 项 | 结果 |
|---|---|
| 游戏回包 LoginMsgReq | 字节 `0a07524553505f4f4b12021000`（与原始模板一致），X-Matched: 1 |
| 资源清单 | 200，返回 tag 列表 + manifestUrl（短时效签名） |
| 按Tag调度 | done 过滤生效，只返回未完成包 |
| 渠道概览 / 请求日志 | 正常 |

## 待办（下一步）
1. 生产环境变量：ASSET_SIGN_SECRET / ASSET_AES_KEY / ASSET_API_TOKEN / ASSET_CDN_BASE（或 R2_* 一套）——当前线上用开发默认值。
2. funcName 精确解析：需真机抓请求体联调（现按 path/query/header/body 文本匹配）。
3. 管理网站前端 + 鉴权 + 数据库（state.Store 换 Postgres/Neon/PocketBase）。
4. 安卓原生客户端：YooAsset + AES Decryptor + OkDownload 接入，改地址去本地化、重签名。
