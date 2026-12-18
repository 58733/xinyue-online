// Package auth 提供账号密码注册/登录与会话 Token。
//
// 设计约束：
//   - 纯标准库实现，无第三方依赖（Railway/Docker 构建快、无供应链风险）。
//   - 密码永不存明文：PBKDF2-HMAC-SHA256 加盐派生，恒定时间比较。
//   - Token 为自包含 HMAC 签名串（类 JWT 的迷你实现）：base64url(payload).base64url(sig)，
//     服务端无状态校验，适合 Railway 多实例/重启不丢会话。
//   - 账号数据落盘到 DATA_DIR/auth_accounts.json，单机够用；接口与 state.Store 对齐，
//     将来换 Postgres 只需替换 UserStore 实现。
//
// 故意不做的事：
//   - 不做手机号/短信验证（用户要求删除，官方入口已停服）。
//   - 不做邮箱验证、不做第三方登录。
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	pbkdf2Iter = 120000
	tokenTTL   = 7 * 24 * time.Hour
	saltBytes  = 16
)

// User 是一个注册账号。
type User struct {
	UID          string    `json:"uid"`
	Username     string    `json:"username"`
	Nickname     string    `json:"nickname"`
	PasswordHash string    `json:"passwordHash"` // hex(PBKDF2)
	Salt         string    `json:"salt"`         // hex
	CreatedAt    time.Time `json:"createdAt"`
}

// public 返回可安全下发给客户端的字段（绝不含 hash/salt）。
func (u *User) public() map[string]interface{} {
	return map[string]interface{}{
		"uid": u.UID, "username": u.Username,
		"nickname": u.Nickname, "createdAt": u.CreatedAt.Format(time.RFC3339),
	}
}

// UserStore 账号持久化抽象。
type UserStore interface {
	FindByUsername(username string) (*User, bool)
	FindByUID(uid string) (*User, bool)
	Create(u *User) error
	All() []*User
}

// FileStore 并发安全的 JSON 文件存储。
type FileStore struct {
	mu     sync.RWMutex
	path   string
	byName map[string]*User
	byUID  map[string]*User
}

func NewFileStore(dir string) *FileStore {
	_ = os.MkdirAll(dir, 0o755)
	s := &FileStore{
		path:   filepath.Join(dir, "auth_accounts.json"),
		byName: map[string]*User{},
		byUID:  map[string]*User{},
	}
	if b, err := os.ReadFile(s.path); err == nil {
		var users []*User
		if json.Unmarshal(b, &users) == nil {
			for _, u := range users {
				s.byName[strings.ToLower(u.Username)] = u
				s.byUID[u.UID] = u
			}
		}
	}
	return s
}

func (s *FileStore) persist() error {
	users := make([]*User, 0, len(s.byUID))
	for _, u := range s.byUID {
		users = append(users, u)
	}
	b, err := json.MarshalIndent(users, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, b, 0o600)
}

func (s *FileStore) FindByUsername(username string) (*User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.byName[strings.ToLower(username)]
	return u, ok
}

func (s *FileStore) FindByUID(uid string) (*User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.byUID[uid]
	return u, ok
}

func (s *FileStore) Create(u *User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.byName[strings.ToLower(u.Username)]; exists {
		return fmt.Errorf("username already exists")
	}
	s.byName[strings.ToLower(u.Username)] = u
	s.byUID[u.UID] = u
	return s.persist()
}

func (s *FileStore) All() []*User {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*User, 0, len(s.byUID))
	for _, u := range s.byUID {
		out = append(out, u)
	}
	return out
}

// Service 认证服务。
type Service struct {
	store  UserStore
	secret []byte
}

func New(store UserStore, secret string) *Service {
	if secret == "" {
		secret = "dev-only-insecure-token-secret-change-me"
		fmt.Fprintln(os.Stderr, "[auth] WARN: AUTH_SECRET 未设置，使用开发密钥（生产必须替换）")
	}
	return &Service{store: store, secret: []byte(secret)}
}

// ---- 密码学工具 ----

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// pbkdf2 单块（dkLen=32）实现，RFC 2898。
func pbkdf2(password, salt []byte, iter, dkLen int) []byte {
	prf := hmac.New(sha256.New, password)
	block := make([]byte, 0, 32)
	prf.Write(salt)
	prf.Write([]byte{0, 0, 0, 1})
	u := prf.Sum(nil)
	t := make([]byte, len(u))
	copy(t, u)
	for i := 1; i < iter; i++ {
		prf.Reset()
		prf.Write(u)
		u = prf.Sum(nil)
		for j := range t {
			t[j] ^= u[j]
		}
	}
	block = append(block, t...)
	return block[:dkLen]
}

func hashPassword(password, saltHex string) string {
	salt, _ := hex.DecodeString(saltHex)
	dk := pbkdf2([]byte(password), salt, pbkdf2Iter, 32)
	return hex.EncodeToString(dk)
}

func checkPassword(password string, u *User) bool {
	got, err := hex.DecodeString(hashPassword(password, u.Salt))
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(u.PasswordHash)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// ---- Token（自包含 HMAC 签名）----

type tokenPayload struct {
	UID string `json:"uid"`
	Exp int64  `json:"exp"`
}

func (s *Service) issueToken(uid string) string {
	p := tokenPayload{UID: uid, Exp: time.Now().Add(tokenTTL).Unix()}
	body, _ := json.Marshal(p)
	b64 := base64.RawURLEncoding.EncodeToString(body)
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(b64))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return b64 + "." + sig
}

// VerifyToken 校验 token，返回 uid。
func (s *Service) VerifyToken(token string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return "", false
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(parts[0]))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(want), []byte(parts[1])) != 1 {
		return "", false
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	var p tokenPayload
	if json.Unmarshal(body, &p) != nil || p.Exp < time.Now().Unix() || p.UID == "" {
		return "", false
	}
	return p.UID, true
}

// ---- HTTP 处理 ----

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, dst interface{}) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10))
	return dec.Decode(dst)
}

// Register 把认证接口挂到 mux。
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("/auth/register", s.handleRegister)
	mux.HandleFunc("/auth/login", s.handleLogin)
	mux.HandleFunc("/auth/me", s.handleMe)
	mux.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]interface{}{
			"service":   "xinyue-auth",
			"endpoints": []string{"POST /auth/register", "POST /auth/login", "GET /auth/me [Bearer token]"},
			"note":      "账号密码认证，无手机号/短信验证",
		})
	})
}

type registerReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Nickname string `json:"nickname"`
}

func (s *Service) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
		return
	}
	var req registerReq
	if readJSON(r, &req) != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid json"})
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 3 || len(req.Username) > 32 {
		writeJSON(w, 400, map[string]string{"error": "username length 3-32"})
		return
	}
	if len(req.Password) < 6 || len(req.Password) > 128 {
		writeJSON(w, 400, map[string]string{"error": "password length 6-128"})
		return
	}
	if _, exists := s.store.FindByUsername(req.Username); exists {
		writeJSON(w, 409, map[string]string{"error": "username already taken"})
		return
	}
	salt := randomHex(saltBytes)
	nickname := req.Nickname
	if strings.TrimSpace(nickname) == "" {
		nickname = req.Username
	}
	u := &User{
		UID:          "u_" + randomHex(8),
		Username:     req.Username,
		Nickname:     nickname,
		Salt:         salt,
		PasswordHash: hashPassword(req.Password, salt),
		CreatedAt:    time.Now(),
	}
	if err := s.store.Create(u); err != nil {
		writeJSON(w, 500, map[string]string{"error": "create user failed: " + err.Error()})
		return
	}
	writeJSON(w, 201, map[string]interface{}{
		"token": s.issueToken(u.UID),
		"user":  u.public(),
	})
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
		return
	}
	var req loginReq
	if readJSON(r, &req) != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid json"})
		return
	}
	u, ok := s.store.FindByUsername(strings.TrimSpace(req.Username))
	if !ok || !checkPassword(req.Password, u) {
		writeJSON(w, 401, map[string]string{"error": "invalid username or password"})
		return
	}
	writeJSON(w, 200, map[string]interface{}{
		"token": s.issueToken(u.UID),
		"user":  u.public(),
	})
}

func (s *Service) handleMe(w http.ResponseWriter, r *http.Request) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		writeJSON(w, 401, map[string]string{"error": "missing bearer token"})
		return
	}
	uid, ok := s.VerifyToken(strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
	if !ok {
		writeJSON(w, 401, map[string]string{"error": "invalid or expired token"})
		return
	}
	u, ok := s.store.FindByUID(uid)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "user not found"})
		return
	}
	writeJSON(w, 200, map[string]interface{}{"user": u.public()})
}
