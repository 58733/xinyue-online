// Package web 把前端静态站点与后端 API 挂在同一个域名/端口下。
//
// 设计：Railway 免费版只暴露一个端口，且不便于单独配静态托管 + 反代。
// 这里用一个顶层分流 Handler：
//   - 已知的 API 前缀（/auth /portal /platform /admin /asset /bootstrap /healthz）
//     原样透传给游戏/后台 mux；
//   - 其它路径按静态文件处理（/assets/... /app_icon.png 等），
//     找不到的 GET 请求回退到 index.html，由前端 SPA 自己路由（/login /shop /dashboard…）。
//
// 这样浏览器访问根域名即可打开玩家中心，前端 fetch 走同源相对路径，无需 CORS。
package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// apiPrefixes 是需要透传给后端 mux 的路径前缀。
var apiPrefixes = []string{
	"/auth", "/portal", "/platform", "/admin", "/asset", "/bootstrap", "/healthz",
}

// Handler 返回分流处理器。
//   - api: 后端 mux（game/portal/admin/asset/bootstrap 全部注册在上面）
//   - webDir: 前端 dist 目录（含 index.html）
func Handler(api http.Handler, webDir string) http.Handler {
	fileServer := http.FileServer(http.Dir(webDir))
	index, _ := os.ReadFile(filepath.Join(webDir, "index.html"))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path

		// 1) API 前缀 → 后端
		for _, pre := range apiPrefixes {
			if p == pre || strings.HasPrefix(p, pre+"/") {
				api.ServeHTTP(w, r)
				return
			}
		}

		// 2) 非 GET/HEAD 且非 API → 让后端兜底（游戏协议 POST 到自定义路径等）
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			api.ServeHTTP(w, r)
			return
		}

		// 3) 静态文件：存在则直接服务
		clean := filepath.Clean(strings.TrimPrefix(p, "/"))
		if clean != "." && clean != "" {
			full := filepath.Join(webDir, clean)
			if info, err := os.Stat(full); err == nil && !info.IsDir() {
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		// 4) SPA fallback → index.html
		if len(index) > 0 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(index)
			return
		}

		// 5) 没有前端产物 → 回落到后端（保持旧行为，不至于 404）
		api.ServeHTTP(w, r)
	})
}
