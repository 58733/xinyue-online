package portal

// auth_compat.go —— 账号统一层。
//
// 目标：游戏原生客户端（ApiClient.kt 调 /auth/*）与网页商城（/portal/*）
// 共用「同一张账号表 portal.json + 同一套 token（PORTAL_SECRET 签发）」。
// 由此实现：游戏里注册的账号，商城直接登录；token 两端互通；一处改密码两端生效。
//
// 客户端期望响应：{token, user:{uid,username,nickname,role}}——本文件严格对齐。
// auth 包保留供历史兼容，但主程序已不再把 /auth/* 路由交给它。

import (
	"net/http"
	"strings"
)

// RegisterAuth 把游戏端认证路由接到平台统一账号体系。
func (s *Service) RegisterAuth(mux *http.ServeMux) {
	mux.HandleFunc("/auth/register", s.handleAuthRegister)
	mux.HandleFunc("/auth/login", s.handleAuthLogin)
	mux.HandleFunc("/auth/me", s.handleAuthMe)
	mux.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]interface{}{
			"service":   "xinyue-auth (unified with portal)",
			"endpoints": []string{"POST /auth/register", "POST /auth/login", "GET /auth/me [Bearer token]"},
			"note":      "与商城共用账号库；账号密码认证，无手机号/短信验证",
		})
	})
}

// findAccount 在统一账号库中按用户名查找（大小写不敏感），调用方需自行持锁或只读。
func (s *Service) findAccount(username string) *Account {
	username = strings.TrimSpace(username)
	for _, a := range s.store.data.Accounts {
		if strings.EqualFold(a.Username, username) {
			return a
		}
	}
	return nil
}

func authUserPublic(a *Account) map[string]interface{} {
	return map[string]interface{}{
		"uid": a.UID, "username": a.Username,
		"nickname": a.Nickname, "role": a.Role,
	}
}

func (s *Service) handleAuthRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct{ Username, Password, Nickname string }
	_ = readJSON(r, &req)
	username := strings.TrimSpace(req.Username)
	if len(username) < 3 || len(username) > 32 {
		writeJSON(w, 400, map[string]string{"error": "账号长度 3-32"})
		return
	}
	if len(req.Password) < 6 || len(req.Password) > 128 {
		writeJSON(w, 400, map[string]string{"error": "密码长度 6-128"})
		return
	}

	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if s.findAccount(username) != nil {
		writeJSON(w, 409, map[string]string{"error": "账号已存在"})
		return
	}
	salt := randomHex(16)
	nick := req.Nickname
	if strings.TrimSpace(nick) == "" {
		nick = username
	}
	acc := &Account{
		UID: "u_" + randomHex(8), Username: username, Nickname: nick,
		Role: RolePlayer, Salt: salt, PasswordHash: hashPassword(req.Password, salt),
		CreatedAt: now(),
	}
	s.store.data.Accounts = append(s.store.data.Accounts, acc)
	if s.store.data.Wallets[acc.UID] == nil {
		s.store.data.Wallets[acc.UID] = &Wallet{UID: acc.UID}
	}
	s.store.persist()
	writeJSON(w, 201, map[string]interface{}{
		"token": s.issueToken(acc), "user": authUserPublic(acc),
		"role": acc.Role, "redirect": "/shop",
	})
}

func (s *Service) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
		return
	}
	var req struct{ Username, Password string }
	_ = readJSON(r, &req)

	s.store.mu.Lock()
	acc := s.findAccount(req.Username)
	if acc == nil || !checkPassword(req.Password, acc) {
		s.store.mu.Unlock()
		writeJSON(w, 401, map[string]string{"error": "账号或密码错误"})
		return
	}
	acc.LastLoginAt = now()
	token := s.issueToken(acc)
	pub := authUserPublic(acc)
	role := acc.Role
	if role == RolePlayer {
		if s.store.data.Wallets[acc.UID] == nil {
			s.store.data.Wallets[acc.UID] = &Wallet{UID: acc.UID}
		}
	}
	s.store.persist()
	s.store.mu.Unlock()
	writeJSON(w, 200, map[string]interface{}{
		"token": token, "user": pub, "role": role, "redirect": redirectFor(role),
	})
}

func (s *Service) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		writeJSON(w, 401, map[string]string{"error": "missing token"})
		return
	}
	uid, _, ok := s.verifyToken(strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
	if !ok {
		writeJSON(w, 401, map[string]string{"error": "invalid token"})
		return
	}
	s.store.mu.RLock()
	var acc *Account
	for _, a := range s.store.data.Accounts {
		if a.UID == uid {
			acc = a
			break
		}
	}
	s.store.mu.RUnlock()
	if acc == nil {
		writeJSON(w, 404, map[string]string{"error": "账号不存在"})
		return
	}
	writeJSON(w, 200, map[string]interface{}{"user": authUserPublic(acc)})
}
