# PROJECT_STATE — 新月同行联机版 / 玩家中心与运营后台

> 更新：2026-12-18。Phase 0–4 主体已完成，站点与安卓启动器均已跑通并验证。

## 当前阶段
Phase 5 交付中 — 管理网站 + 安卓启动器（统一账号/选服）已完成并验证，等待部署上线与用户签字。

## 已确认决策（全程）
- **底座**：`kinsenka626/GM` 前端克隆到 `/workspace/gm-base`，完全重写为双角色 SPA；后端用现有 Go 服务承载。
- **统一账号**：游戏端 `/auth/*` 与商城 `/portal/*` 共用同一张账号表 `portal.json` + 同一套 token（PORTAL_SECRET）。游戏注册=商城登录，token 互通。旧 auth 包保留但不再注册路由。
- **提取落点**：游戏内核确有邮件系统（GetMailsBriefInfo/GetMailsDetailInfo/MailModule/SaveMailDataMgr）。商城购买/兑换/发放 → 待发放队列 → 生成带附件游戏内邮件 → 邮箱领取。
- **选服**：3 个区服 × 500 人上限（s1 初鸣 / s2 潮涌 / s3 长明），定义放 bootstrap 配置可热改，账号绑定区服，进入时校验人数。
- **兑换码**：管理员建码（奖励/次数/有效期/启停），玩家输入兑换到仓库，防重复兑换。
- **更新策略**：启动器增量下载（bootstrap 下发版本/CDN/tags）；全活动开启、跳过教程由 bootstrap 下发开关控制。
- **登录**：单一登录页，零管理员痕迹，按后端 redirect 自动分流（玩家→/shop，管理员→/dashboard）。

## 已完成（产物路径）
| 模块 | 路径 | 状态 |
|---|---|---|
| Go 后端总入口 | `cmd/server/main.go` | 编译通过 |
| 统一账号 | `internal/portal/auth_compat.go` | E2E 通过 |
| 运营平台业务 | `internal/portal/{portal,player,platform,store,defaults}.go` | E2E 通过 |
| 兑换码 | `internal/portal/redeem.go` | E2E 通过 |
| 选服 | `internal/portal/server.go` | E2E 通过 |
| 启动引导 | `internal/bootstrap/bootstrap.go` + `config/bootstrap/runtime.json` | E2E 通过 |
| 前端站点源码 | `/workspace/gm-base/src/`（5 玩家页 + 11 管理页） | 构建通过 |
| 前端构建产物 | `/workspace/gm-base/dist/` | 浏览器实测通过 |
| 本地一站式预览 | `serve_site.py`（静态+API反代，端口 8080） | 实测通过 |
| 安卓启动器源码 | `client/app/src/main/java/.../`（Bootstrap/ApiClient/TokenStore/LauncherActivity + 选服 UI） | 编译通过 |
| 安卓启动器 APK | `client/release/新月同行_启动器_v1.5.300-1.apk`（7MB，包名 com.firewick.xinyuelauncher） | assembleDebug 成功 |

## 验证结果
- Go：`go build ./...` / `go vet ./...` 通过。
- 端到端：18 项全绿（统一账号4 + 选服5 + 兑换码6 + 回归3）。
- 前端：`npm run build` 成功；Playwright 实测登录分流、商城/后台渲染无破版、无 pageerror。
- 客户端选服链路：13 项全绿（统一账号注册+token 互通、区服字段对齐、进入/换服、选中状态）。
- 客户端编译：`gradle assembleDebug` BUILD SUCCESSFUL；修 `<queries>` 位置与链式赋值两处编译阻塞。

## 下一步（≤3）
1. **部署上线（需用户点头）**：Go 后端上 Railway，前端 dist 上静态托管 + nginx 反代 API（见 `SITE_DELIVERY.md`）。
2. 生产安全：改默认管理员 root/root、设置 AUTH/PORTAL/ADMIN/ASSET 各 secret 环境变量。
3. 真机验证 APK：安装启动器 + 官方内核，走一遍选服→进游戏；内核侧邮件领取需实测。

## 环境事实（务必保留）
- 团队调度工具（TeamCreate/SendMessage）在当前运行时不可用 → 主理人直接执行（已向用户说明降级）。
- Go 1.23 / Node 22 / npm（官方源；腾讯镜像 frac 包 EALLOWREMOTE 不可用）/ Playwright+chromium 可用。
- 线上域名：`https://xinyue-server-production.up.railway.app`（旧版后端，本轮新功能尚未部署）。
- 本地预览：先起后端(:18080)，再 `python3 serve_site.py --port 8080`，浏览器开 `http://localhost:8080`。
- 默认管理员：root / root（登录页无管理员字样，直接输此账号进后台）。
