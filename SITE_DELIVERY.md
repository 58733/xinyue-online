# 新月同行 · 玩家中心 & 运营后台 — 交付说明

网站已完成、已本地跑通、已浏览器实测。这是给非技术读者也能照做的说明。

## 一、现在就能看（本地预览）

在沙箱里已启动两个服务，浏览器打开：

```
http://localhost:8080
```

- 这是**同一个入口**：前端站点 + 后端 API 都由 8080 提供（内部反代到后端 18080）。
- 若服务停了，两条命令重启：
  ```bash
  cd /workspace/xinyue-online
  # 终端1：后端
  MOCKCFG_DIR=./config/mockcfg ASSET_CONFIG_DIR=./config/asset DATA_DIR=/tmp/xy-data-v2 \
    BOOTSTRAP_SEED=./config/bootstrap/runtime.json PORTAL_SECRET=testsecret ADMIN_TOKEN=testtoken \
    GAME_ADDR=127.0.0.1:18080 ./server
  # 终端2：站点
  python3 serve_site.py --site ../gm-base/dist --api http://127.0.0.1:18080 --port 8080
  ```

## 二、两个账号怎么进（登录页看不出管理员痕迹）

登录页只有一个干净的表单（登录/注册两个 tab），**没有任何"管理员"字样**。系统按账号身份自动分流：

| 你是 | 输入 | 进去后 |
|---|---|---|
| 管理员 | 账号 `root` 密码 `root` | 自动进**运营控制台** `/dashboard` |
| 玩家 | 用游戏里注册的账号密码，或在注册 tab 新注册 | 自动进**玩家商城** `/shop` |

> 生产上线前务必改掉 root/root 默认密码，并设置环境变量密钥。

## 三、玩家端有什么

- **商城**：分类浏览礼包、平台币兑换；顶栏实时显示平台币。
- **签到**：每天 +10 平台币，连续签到累计。
- **兑换码**：输入管理员发的兑换码，奖励直接进仓库（防重复兑换）。
- **仓库**：所有奖励暂存于此，**一键提取** → 生成带附件游戏内邮件 → 进游戏邮箱领取。
- **选服**：3 个区服（每服 500 人上限），可选进入，满员提示换服。
- **账号互通**：游戏客户端注册的账号可直接登录本站，token 两端通用。

## 四、管理端有什么（全服统一管理）

左侧 11 个模块：

| 模块 | 能做什么 |
|---|---|
| 总览 | 全服玩家数/订单/平台币/待发放等实时统计 |
| 物品发放 | 给指定玩家发任意游戏物品（走待发放→游戏邮件） |
| **兑换码** | 建码：绑定奖励/最大次数/有效期/启停；查看兑换记录 |
| 公告 | 发布/编辑/下线公告（发布后玩家可见） |
| 活动 | 新建/上下线活动、时间、配置 JSON，全服即时生效 |
| 卡池与角色 | 编辑 UP 角色、基础概率、保底次数 |
| 商城管理 | 增删改商品：价格/库存/内含物品/上下架 |
| 玩家管理 | 查看所有玩家、平台币、所选区服，快捷发物品 |
| **区服管理** | 增删区服、改容量/状态，保存后客户端下次启动生效（免重装） |
| 管理员与权限 | 新建 GM/客服，按角色分配权限码 |
| 操作日志 | 所有后台操作可追溯 |

> 关于"历史所有活动/官方关服活动档案"：后台能管理你录入的任何活动，但我们手上只有客户端解包残留的 `Activity1~11` 等十几个配置，**并不掌握官方关服时的完整活动清单**——那部分需人工考据录入，无法从包里自动还原。

## 五、资源体积事实

解包总 2.1G，其中游戏资源 assets 1.8G（`First.zip` 855M + 大量视频 mp4）。这是第三方单机版打包进去的量，不等于官方全量。本站资源走增量分发（启动器按 tag 拉包），不是一次性下 1.8G。

## 六、生产部署要点

1. **后端**：`Dockerfile` 已含 config/mockcfg、config/asset、config/bootstrap 复制；部署到 Railway（现域名 `xinyue-server-production.up.railway.app`），设置环境变量 `PORTAL_SECRET`/`ADMIN_TOKEN`/`ASSET_*`。本轮新功能需重新部署才生效。
2. **前端**：把 `/workspace/gm-base/dist` 传静态托管（Railway 静态 / Vercel / 自建 nginx 均可），并配同域反代：
   ```
   location / { try_files $uri $uri/ /index.html; }   # SPA
   location /(portal|platform|auth|bootstrap|admin|asset|game|healthz)/ { proxy_pass http://后端; }
   ```
   `src/api/index.ts` 的 `baseURL` 生产留空即走同域相对路径。
3. **区服管理鉴权**：区服保存走 `/admin/bootstrap`，需 `X-Admin-Token`，前端从 `VITE_ADMIN_TOKEN` 读取，须与后端 `ADMIN_TOKEN` 一致。

## 七、已验证

- 端到端 18 项全绿（统一账号 4 + 选服 5 + 兑换码 6 + 回归 3）。
- 浏览器实测：登录分流正确、商城与后台渲染无破版、官方图标正常、无 JS 报错。
