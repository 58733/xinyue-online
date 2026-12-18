package portal

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// Service 运营平台服务。
type Service struct {
	store      *PortalStore
	secret     []byte
	adminToken string
	serverDefs serverProvider
}

func New(store *PortalStore, secret string) *Service {
	store.EnsureDefaults()
	if secret == "" {
		secret = "dev-only-portal-secret-change-me"
	}
	return &Service{store: store, secret: []byte(secret)}
}

func (s *Service) SetAdminToken(t string) { s.adminToken = t }

// Register 注册所有 portal/platform 路由。
func (s *Service) Register(mux *http.ServeMux) {
	// 统一账号：游戏端 /auth/* 与商城 /portal/* 共用账号库与 token
	s.RegisterAuth(mux)
	// 认证（公开）
	mux.HandleFunc("/portal/login", s.handleLogin)
	mux.HandleFunc("/portal/register", s.handlePortalRegister)
	mux.HandleFunc("/portal/me", s.auth(s.handleMe))
	// 玩家端
	mux.HandleFunc("/portal/wallet", s.auth(s.handleWallet))
	mux.HandleFunc("/portal/signin", s.auth(s.handleSignin))
	mux.HandleFunc("/portal/shop/items", s.auth(s.handleShopList))
	mux.HandleFunc("/portal/shop/buy", s.auth(s.handleBuy))
	mux.HandleFunc("/portal/warehouse", s.auth(s.handleWarehouse))
	mux.HandleFunc("/portal/withdraw", s.auth(s.handleWithdraw))
	mux.HandleFunc("/portal/notices", s.auth(s.handleNotices))
	mux.HandleFunc("/portal/redeem", s.auth(s.handleRedeem))
	mux.HandleFunc("/portal/servers", s.auth(s.handleServers))
	mux.HandleFunc("/portal/server/enter", s.auth(s.handleServerEnter))
	// 管理员端（权限在 handler 内校验）
	mux.HandleFunc("/platform/grant", s.auth(s.requirePerm("send_item", s.handleGrant)))
	mux.HandleFunc("/platform/notices", s.auth(s.requirePerm("notice", s.handleAdminNotices)))
	mux.HandleFunc("/platform/activities", s.auth(s.requirePerm("activity", s.handleActivities)))
	mux.HandleFunc("/platform/gacha", s.auth(s.requirePerm("gacha", s.handleGacha)))
	mux.HandleFunc("/platform/shop", s.auth(s.requirePerm("shop", s.handleAdminShop)))
	mux.HandleFunc("/platform/accounts", s.auth(s.requirePerm("player_view", s.handleAccounts)))
	mux.HandleFunc("/platform/logs", s.auth(s.requirePerm("log_view", s.handleLogs)))
	mux.HandleFunc("/platform/admins", s.auth(s.requirePerm("admin_manage", s.handleAdmins)))
	mux.HandleFunc("/platform/redeem", s.auth(s.requirePerm("shop", s.handleAdminRedeem)))
	mux.HandleFunc("/platform/summary", s.auth(s.handleSummary))
}

// ---- HTTP helpers ----

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, dst interface{}) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(dst)
}

type ctxKey string
const ctxAccount ctxKey = "account"

// auth 中间件：Bearer token → account 注入 r.Context。
func (s *Service) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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
			writeJSON(w, 401, map[string]string{"error": "account not found"})
			return
		}
		next(w, withAccount(r, acc))
	}
}

func withAccount(r *http.Request, a *Account) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxAccount, a))
}

func accountOf(r *http.Request) *Account {
	if a, ok := r.Context().Value(ctxAccount).(*Account); ok {
		return a
	}
	return nil
}

// requirePerm 校验权限码（超管自动全通过）。
func (s *Service) requirePerm(perm string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := accountOf(r)
		if a == nil {
			writeJSON(w, 401, map[string]string{"error": "no account"})
			return
		}
		if a.Role == RoleSuperAdmin {
			next(w, r)
			return
		}
		ok := false
		for _, p := range a.Permissions {
			if p == perm {
				ok = true
				break
			}
		}
		if !ok {
			writeJSON(w, 403, map[string]string{"error": "forbidden"})
			return
		}
		next(w, r)
	}
}

func (a *Account) public() map[string]interface{} {
	return map[string]interface{}{
		"uid": a.UID, "username": a.Username, "nickname": a.Nickname,
		"role": a.Role, "permissions": a.Permissions,
	}
}

func (s *Service) audit(operator, action, target, detail string) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	s.store.data.AuditLogs = append(s.store.data.AuditLogs, &AuditLog{
		ID: newID("log_"), Operator: operator, Action: action, Target: target,
		Detail: detail, CreatedAt: now(),
	})
	if len(s.store.data.AuditLogs) > 2000 {
		s.store.data.AuditLogs = s.store.data.AuditLogs[len(s.store.data.AuditLogs)-2000:]
	}
	s.store.persist()
}

// ---- 认证 ----

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"}); return
	}
	var req struct{ Username, Password string }
	_ = readJSON(r, &req)
	username := strings.TrimSpace(req.Username)

	s.store.mu.Lock()
	var acc *Account
	for _, a := range s.store.data.Accounts {
		if strings.EqualFold(a.Username, username) { acc = a; break }
	}
	if acc == nil {
		// 统一错误文案，不暴露账号是否存在（防用户枚举）
		s.store.mu.Unlock()
		writeJSON(w, 401, map[string]string{"error": "账号或密码错误"})
		return
	}
	if !checkPassword(req.Password, acc) {
		s.store.mu.Unlock()
		writeJSON(w, 401, map[string]string{"error": "账号或密码错误"})
		return
	}
	acc.LastLoginAt = now()
	token := s.issueToken(acc)
	pub := acc.public()
	role := acc.Role
	s.store.persist()
	s.store.mu.Unlock()

	// 玩家首次登录初始化钱包
	if role == RolePlayer {
		s.store.mu.Lock()
		if s.store.data.Wallets[acc.UID] == nil {
			s.store.data.Wallets[acc.UID] = &Wallet{UID: acc.UID}
		}
		s.store.persist()
		s.store.mu.Unlock()
	}
	writeJSON(w, 200, map[string]interface{}{
		"token": token, "user": pub, "role": role,
		"redirect": redirectFor(role),
	})
}

func redirectFor(role string) string {
	switch role {
	case RolePlayer: return "/shop"
	default: return "/dashboard"
	}
}

// 玩家注册：与 /auth/register 共享账号，但平台侧再建一份（role=player）。
func (s *Service) handlePortalRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"}); return
	}
	var req struct{ Username, Password, Nickname string }
	_ = readJSON(r, &req)
	username := strings.TrimSpace(req.Username)
	if len(username) < 3 || len(req.Password) < 6 {
		writeJSON(w, 400, map[string]string{"error": "账号≥3位，密码≥6位"}); return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	for _, a := range s.store.data.Accounts {
		if strings.EqualFold(a.Username, username) {
			writeJSON(w, 409, map[string]string{"error": "账号已存在"}); return
		}
	}
	salt := randomHex(16)
	acc := &Account{
		UID: "p_" + randomHex(8), Username: username, Nickname: req.Nickname,
		Role: RolePlayer, Salt: salt, PasswordHash: hashPassword(req.Password, salt), CreatedAt: now(),
	}
	if acc.Nickname == "" { acc.Nickname = username }
	s.store.data.Accounts = append(s.store.data.Accounts, acc)
	s.store.data.Wallets[acc.UID] = &Wallet{UID: acc.UID}
	s.store.persist()
	writeJSON(w, 201, map[string]interface{}{
		"token": s.issueToken(acc), "user": acc.public(), "role": RolePlayer, "redirect": "/shop",
	})
}

func (s *Service) handleMe(w http.ResponseWriter, r *http.Request) {
	a := accountOf(r)
	writeJSON(w, 200, map[string]interface{}{"user": a.public(), "role": a.Role})
}
