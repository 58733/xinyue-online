// Package main 是「新月同行联机版」服务端的启动入口。
//
// 设计目标（对应部署思路图）：
//   - 把原本塞在 libmockgo.so (Android arm64) 里的 Go mock 服务端，用纯 Go 在
//     linux/amd64 上原生重建，从而可以直接跑在 Railway 容器里；
//   - 复用从客户端提取的明文配置 (config/mockcfg)，按 funcName 命中回包模板；
//   - 单进程暴露两个 HTTP 服务：游戏服 (GAME) 与管理后台 (ADMIN)，
//     Railway 免费版只暴露一个端口，故默认把管理台挂在游戏服的 /admin 路径下，
//     也可通过 ADMIN_ADDR 单独监听（本地调试用）。
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"xinyue-online/internal/admin"
	"xinyue-online/internal/asset"
	"xinyue-online/internal/bootstrap"
	"xinyue-online/internal/game"
	"xinyue-online/internal/portal"
	"xinyue-online/internal/state"
	"xinyue-online/internal/web"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.Println("== 新月同行联机版服务端 ==")

	// 1) 加载存档状态层（单机 -> 多账号的插口已在此抽象）
	store := state.NewMemoryStore(env("DATA_DIR", "./data"))
	// TODO(admin): 接 Railway Postgres / Neon / PocketBase，替换 store 实现即可联网化多账号。
	//   interface state.Store 已定义 SaveAccount/LoadAccount/ListAccounts/UpsertProgress。

	// 2) 游戏服务端：读取明文 mockcfg，按 funcName 回包
	gameSrv := game.New(game.Options{
		ConfigDir: env("MOCKCFG_DIR", "./config/mockcfg"),
		Store:     store,
		TLSCert:   env("TLS_CERT", ""),
		TLSKey:    env("TLS_KEY", ""),
	})

	// 3) 账号认证（统一）：游戏原生客户端的 /auth/* 与网页商城的 /portal/*
	//    共用同一张账号表 portal.json + 同一套 token（PORTAL_SECRET 签发）。
	//    游戏里注册的账号可直接登录商城，token 互通。见 internal/portal/auth_compat.go。
	//    旧 auth 包保留作历史兼容，但不再单独注册路由，避免账号库分裂。

	// 3.5) 启动引导配置（免重装热接入）：APK 只写死引导域名，其余由服务端下发。
	//      后台改 runtime.json 或 POST /admin/bootstrap 后，客户端下次启动即生效。
	bootSvc := bootstrap.New(
		filepath.Join(env("DATA_DIR", "./data"), "runtime_bootstrap.json"),
		env("BOOTSTRAP_SEED", "./config/bootstrap/runtime.json"),
		env("ADMIN_TOKEN", ""),
	)
	bootSvc.Register(gameSrv.Mux())

	// 3.6) 运营平台：双角色登录 / 玩家商城签到 / 管理员发放与配置（Go 后端承载）。
	portalSvc := portal.New(portal.NewPortalStore(env("DATA_DIR", "./data")), env("PORTAL_SECRET", ""))
	portalSvc.SetAdminToken(env("ADMIN_TOKEN", ""))
	// 区服定义从 bootstrap 注入：后台改 runtime.json 的 servers 即热生效。
	portalSvc.SetServerProvider(func() []portal.ServerDef {
		out := make([]portal.ServerDef, 0)
		for _, d := range bootSvc.Raw().Servers {
			out = append(out, portal.ServerDef{ID: d.ID, Name: d.Name, Capacity: d.Capacity, Status: d.Status})
		}
		if len(out) == 0 {
			out = append(out, portal.ServerDef{ID: "s1", Name: "新月一区", Capacity: 500, Status: "open"})
		}
		return out
	})
	portalSvc.Register(gameSrv.Mux())

	// 4) 管理后台 API（管理网站插口）。挂到游戏服的 /admin 下，Railway 单端口即可用。
	admin.Register(gameSrv.Mux(), store, gameSrv)

	// 4) 资源分发服务：版本清单 / 短时效签名 URL / 按 Tag 调度。
	//    Go 只签 URL + 发清单，不托管大文件、不做下载队列。
	assetSvc := asset.New(asset.Options{
		ConfigDir:  env("ASSET_CONFIG_DIR", "./config/asset"),
		SignSecret: env("ASSET_SIGN_SECRET", ""),
		CDNAndBase: env("ASSET_CDN_BASE", ""),
		AESKeyHex:  env("ASSET_AES_KEY", ""),
		APIToken:   env("ASSET_API_TOKEN", ""),
		R2Endpoint: env("R2_ENDPOINT", ""),
		R2Bucket:   env("R2_BUCKET", ""),
		R2Region:   env("R2_REGION", ""),
		R2Access:   env("R2_ACCESS_KEY", ""),
		R2Secret:   env("R2_SECRET_KEY", ""),
	})
	asset.Register(gameSrv.Mux(), assetSvc)

	gameAddr := env("GAME_ADDR", ":8080")
	if p := os.Getenv("PORT"); p != "" { // Railway 注入 PORT
		gameAddr = ":" + p
	}

	// 前端静态站点与 API 同域：已知 API 前缀透传给后端，其余走静态文件/SPA fallback。
	// 未配置 WEB_DIR 时保持纯 API 行为（老部署/独立管理端不受影响）。
	var rootHandler http.Handler = gameSrv.Mux()
	if webDir := env("WEB_DIR", ""); webDir != "" {
		if _, err := os.Stat(filepath.Join(webDir, "index.html")); err == nil {
			rootHandler = web.Handler(gameSrv.Mux(), webDir)
			log.Printf("[web] 静态站点已挂载: %s", webDir)
		} else {
			log.Printf("[web] WEB_DIR=%s 无 index.html，跳过静态站点挂载", webDir)
		}
	}

	httpServer := &http.Server{
		Addr:              gameAddr,
		Handler:           rootHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// 可选：独立管理端口（本地调试），默认关闭
	var adminServer *http.Server
	if a := os.Getenv("ADMIN_ADDR"); a != "" {
		mux := http.NewServeMux()
		admin.Register(mux, store, gameSrv)
		asset.Register(mux, assetSvc)
		bootSvc.Register(mux)
		portalSvc.Register(mux)
		adminServer = &http.Server{Addr: a, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		go func() {
			log.Printf("[admin] 独立管理端口监听 %s", a)
			if err := adminServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("[admin] listen err: %v", err)
			}
		}()
	}

	go func() {
		log.Printf("[game] 游戏服监听 %s (config=%s)", gameAddr, env("MOCKCFG_DIR", "./config/mockcfg"))
		var err error
		if gameSrv.TLSEnabled() {
			err = httpServer.ListenAndServeTLS(gameSrv.TLSCert(), gameSrv.TLSKey())
		} else {
			err = httpServer.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[game] listen err: %v", err)
		}
	}()

	// 优雅退出
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("收到退出信号，正在关闭…")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
	if adminServer != nil {
		_ = adminServer.Shutdown(ctx)
	}
	log.Println("已关闭")
}
