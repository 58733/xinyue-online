package portal

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"
)

const (
	pbkdf2Iter = 120000
	tokenTTL   = 7 * 24 * time.Hour
)

// newAdmin 创建一个管理员账号（密码加盐哈希）。
func newAdmin(username, password, role, now string) *Account {
	salt := randomHex(16)
	return &Account{
		UID:          "a_" + randomHex(8),
		Username:     username,
		Nickname:     username,
		Role:         role,
		Salt:         salt,
		PasswordHash: hashPassword(password, salt),
		Permissions:  permissionsForRole(role),
		CreatedAt:    now,
	}
}

// newPlayer 由 /auth 注册的用户同步创建平台玩家账号。
func newPlayer(uid, username, nickname, passwordHash, salt, now string) *Account {
	return &Account{
		UID: uid, Username: username, Nickname: nickname, Role: RolePlayer,
		PasswordHash: passwordHash, Salt: salt, CreatedAt: now,
	}
}

func permissionsForRole(role string) []string {
	switch role {
	case RoleSuperAdmin:
		return []string{"send_item", "notice", "activity", "gacha", "shop", "player_view", "log_view", "admin_manage"}
	case RoleGMAdmin:
		return []string{"send_item", "notice", "activity", "gacha", "shop", "player_view", "log_view"}
	case RoleCS:
		return []string{"player_view"}
	default:
		return []string{}
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func pbkdf2(password, salt []byte, iter, dkLen int) []byte {
	prf := hmac.New(sha256.New, password)
	prf.Write(salt)
	prf.Write([]byte{0, 0, 0, 1})
	u := prf.Sum(nil)
	t := append([]byte{}, u...)
	for i := 1; i < iter; i++ {
		prf.Reset()
		prf.Write(u)
		u = prf.Sum(nil)
		for j := range t {
			t[j] ^= u[j]
		}
	}
	return t[:dkLen]
}

func hashPassword(password, saltHex string) string {
	salt, _ := hex.DecodeString(saltHex)
	return hex.EncodeToString(pbkdf2([]byte(password), salt, pbkdf2Iter, 32))
}

func checkPassword(password string, a *Account) bool {
	want, err := hex.DecodeString(a.PasswordHash)
	if err != nil {
		return false
	}
	got, _ := hex.DecodeString(hashPassword(password, a.Salt))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// issueToken 自包含 HMAC token，payload 带 uid/role/过期时间。
func (s *Service) issueToken(a *Account) string {
	body := a.UID + "|" + a.Role + "|" + time.Now().Add(tokenTTL).Format("20060102150405")
	b64 := base64.RawURLEncoding.EncodeToString([]byte(body))
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(b64))
	return b64 + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verifyToken 返回 uid, role, ok。
func (s *Service) verifyToken(token string) (string, string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return "", "", false
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(parts[0]))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(want), []byte(parts[1])) != 1 {
		return "", "", false
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", "", false
	}
	segs := strings.Split(string(body), "|")
	if len(segs) != 3 {
		return "", "", false
	}
	// 校验过期时间
	exp, err := time.Parse("20060102150405", segs[2])
	if err != nil || time.Now().After(exp) {
		return "", "", false
	}
	return segs[0], segs[1], true
}
