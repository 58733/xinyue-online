# Spec — 新月同行 运营平台 v1.0

> 生成日期：2026-12-17
> 状态：已确认（用户已拍板三项骨架决策）
> 依据：用户原话 + 解包实证 + kinsenka626/GM 底座接口文档

---

## 1. 产品定义

- **一句话**：一个账号一个登录页，玩家进商城签到攒币买礼包、一键提取到游戏邮箱；管理员进超详细的运营后台发放物品、编辑公告/活动/卡池/角色/概率。
- **目标用户**：① 玩家（游戏内注册账号）；② 管理员（超级管理/GM/客服三级）。
- **核心问题**：停服游戏需要一个可持续的运营与福利分发平台，且管理员后续能热接入管理，不用重装客户端。

## 2. MVP 范围（P0，锁定）

| 编号 | 功能 | 角色 | 验收摘要 |
|------|------|------|----------|
| AC-01 | 单一登录页 + 身份分流 | 全部 | 输入游戏账号→玩家商城；输入管理员账号→运营后台；登录页无任何"管理员"字样 |
| AC-02 | 玩家每日签到送 10 平台币 | 玩家 | 每账号每天仅一次，重复签到返回已签到 |
| AC-03 | 平台币累积 + 余额查询 | 玩家 | 签到/发放累加，购买扣减，余额不为负 |
| AC-04 | 商城浏览（游戏内所有物品/礼包） | 玩家 | 按分类列出商品，含价格/详情/库存 |
| AC-05 | 购买商品 → 进网站仓库 | 玩家 | 扣币成功即入仓库，余额不足拒绝 |
| AC-06 | 仓库 + 一键提取到游戏邮箱 | 玩家 | 提取生成带附件游戏内邮件，写待发放表，幂等 |
| AC-07 | 管理员发放任意物品给玩家 | 管理员 | 按 UID/账号发放，写待发放表，记审计日志 |
| AC-08 | 公告编辑（发布/下线/排序） | 管理员 | 草稿→发布→下线状态流转 |
| AC-09 | 活动上线/下线 + 排期 | 管理员 | 活动开关写入 bootstrap/mockcfg，玩家可见状态变更 |
| AC-10 | 卡池/常驻角色/概率编辑 | 管理员 | 卡池 UP 角色、概率条、保底编辑并持久化 |
| AC-11 | 操作日志审计 | 管理员 | 所有写操作记录操作人/时间/内容，可筛选 |
| AC-12 | RBAC 三级权限 | 管理员 | 超管全部；GM 运营；客服只读 |
| AC-13 | 后台热接入免重装 | 系统 | 改 bootstrap/商城配置后客户端/网站下次进入生效 |

## 3. 明确不做（Out-of-Scope，锁定）

| 不做 | 原因 | 何时考虑 |
|------|------|----------|
| 真实支付/充值 | 涉及钱与合规，平台币靠签到/后台发放 | v2 + 合规评估 |
| 手机号/短信验证 | 官方入口已停服，用户明确删除 | 不做 |
| 游戏二进制修改 | 改 libil2cpp.so 风险高不可验证 | 不做 |
| 多游戏通用化 | 当前只服务新月同行 | v2 |

## 4. 技术架构（锁定）

| 层 | 技术 | 版本 | 理由 |
|----|------|------|------|
| 后端 | Go 标准库 net/http | 1.23 | 复用现有服务端，单进程单端口，已部署 |
| 存储 | JSON 文件（DATA_DIR） | - | 现有 store 模式，零外部依赖；接口抽象便于后续换 DB |
| 管理端前端 | Vue3 + TS + Vite + Element Plus | gm-base 底座 | 用户选定底座 |
| 玩家端前端 | Vue3（同一 SPA 内按角色渲染） | 同上 | 单一登录页分流 |
| 鉴权 | HMAC Token（复用 auth 包）+ bcrypt 级 PBKDF2 | - | 复用现有 auth，密码加盐哈希 |
| 图标 | 官方资源 / Element Plus 图标 | - | 禁 emoji、禁 AI 图标 |

## 5. API 端点清单（锁定）

### 5.1 认证（单一登录，身份分流）
| Method | Path | 功能 | 鉴权 |
|--------|------|------|------|
| POST | `/portal/login` | 账号密码登录，返回 role + token | 否 |
| POST | `/portal/register` | 玩家注册（复用 /auth/register） | 否 |
| GET | `/portal/me` | 当前身份信息 | Bearer |

登录响应 role=`super_admin|gm_admin|cs|player`，前端据此分流到后台或商城。

### 5.2 玩家端（需 player/admin token）
| Method | Path | 功能 |
|--------|------|------|
| GET | `/portal/shop/items` | 商城商品列表（可按 category 过滤） |
| POST | `/portal/shop/buy` | 购买 `{itemId}` → 扣币入仓库 |
| POST | `/portal/signin` | 每日签到 +10 平台币 |
| GET | `/portal/wallet` | 平台币余额 + 签到状态 |
| GET | `/portal/warehouse` | 仓库列表 |
| POST | `/portal/withdraw` | 一键提取 `{ids?}` → 生成游戏邮件 |
| GET | `/portal/notices` | 已发布公告列表 |

### 5.3 管理员端（需 gm_admin+ token）
| Method | Path | 功能 | 权限 |
|--------|------|------|------|
| POST | `/platform/grant` | 发放物品给玩家 | send_item |
| GET/POST | `/platform/notices` | 公告增删改 | notice |
| GET/POST | `/platform/activities` | 活动上下线/排期 | activity |
| GET/POST | `/platform/gacha` | 卡池/角色/概率编辑 | gacha |
| GET/POST | `/platform/shop` | 商城商品/价格/详情管理 | shop |
| GET | `/platform/accounts` | 玩家账号列表 | player_view |
| GET | `/platform/logs` | 操作日志 | log_view |
| GET/POST | `/platform/admins` | 管理员与权限管理 | super_admin |

### 5.4 现有接口保持不变
`/auth/*`、`/asset/*`、`/admin/*`、`/bootstrap`、`/healthz`

## 6. 数据模型（锁定，落 data/portal.json + data/platform.json）

```
Account: uid, username, nickname, role, passwordHash, salt, createdAt
Wallet:  uid, coins, lastSignin(YYYY-MM-DD), signinStreak
ShopItem: id, name, category, desc, price, icon, stock, enabled, items[{itemId,count}]
WarehouseRow: id, uid, itemId, count, source, createdAt
Delivery: id, uid, itemId, count, reason, status(pending/sent), createdAt  # 待发放→游戏邮件
Notice: id, title, type, content, priority, status(draft/published/offline), createdAt
Activity: id, name, enabled, startAt, endAt, config
GachaPool: id, name, upRoles[], baseRate, pity, enabled, config
AuditLog: id, operator, action, target, detail, createdAt
```

## 7. 关键规则（锁定）

1. **身份分流**：登录时按用户名匹配——管理员表命中→后台角色；玩家表命中→player。登录页 UI 无任何管理员字样。
2. **签到**：按 `lastSignin==今天` 判定，一天一次，+10 币，连续天数累加。
3. **购买**：先校验余额与 enabled，扣币 + 入仓库在同一事务（内存锁）内完成，防超卖。
4. **提取/发放**：统一写 `Delivery(pending)`；游戏内核 `GetMailsBriefInfo`/`GetMailsDetailInfo` 请求命中时，由 game server 把该 uid 的 pending delivery 包装成邮件附件回包，标记 sent（幂等：仅回一次后转 sent）。
5. **游戏邮件证据**：metadata 已证实 `GetMailsBriefInfo`、`GetMailsDetailInfo`、`MailModule`、`SaveMailDataMgr`、`AddItem` 存在。回包格式需对照 reply_templates 现有结构扩展（见实现注记）。
6. **RBAC**：super_admin=全部；gm_admin=除 admins 外全部；cs=只读；player=仅玩家端。

## 8. 安全（大厂规范）

- 密码：PBKDF2-HMAC-SHA256 加盐（复用 auth 包），恒定时间比较。
- Token：HMAC 自包含签名，7 天有效，HttpOnly Cookie + Authorization 双通道。
- 管理接口：Bearer token + 权限码校验；敏感操作（发放/改概率）写审计日志。
- 传输：全站 HTTPS（Railway 边缘终止），禁止明文凭据落地。
- 登录页：不暴露管理员入口、不显示角色选项、不做用户枚举（统一错误文案）。
- CORS：白名单，生产收紧。

## 9. 页面清单

前端 SPA（gm-base 改造）：
- `/login` 单一登录页（无管理员痕迹）
- 玩家登录后：`/shop` 商城、`/signin` 签到、`/warehouse` 仓库、`/me` 我的
- 管理员登录后：`/dashboard` 总览、`/grant` 发放、`/notices` 公告、`/activities` 活动、`/gacha` 卡池、`/shop-admin` 商城管理、`/players` 玩家、`/admins` 权限、`/logs` 日志

## 10. 端到端验证

```bash
# 后端
go build ./... && go vet ./...
# 本地起服务
DATA_DIR=./data go run ./cmd/server
# 登录分流
curl -X POST :8080/portal/login -d '{"username":"admin","password":"..."}'
# 签到
curl -X POST :8080/portal/signin -H 'Authorization: Bearer <token>'
# 购买→仓库→提取
curl -X POST :8080/portal/shop/buy -H 'Authorization: Bearer <t>' -d '{"itemId":"..."}'
# 前端
cd gm-base && npm install && npm run build
```

## 11. 内嵌已知坑
- 游戏内核回包是自定义 protobuf 外壳（RESP_OK + paramsHex），邮件接口需按此格式构造，不能裸 JSON。
- metadata 里的类名来自 IL2CPP 字符串堆，需二次确认 funcName 与 mock 请求的映射。
- Go 后端 `MemoryStore` 重启丢数据，运营数据（商城/公告/卡池）必须落盘 DATA_DIR。
