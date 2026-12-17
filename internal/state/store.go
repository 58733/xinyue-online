// Package state 定义存档/账号状态层。
//
// 这层是把原离线版「单玩家、本地存档」改造成「多账号、联网存档」的关键插口。
// 当前提供 MemoryStore（单机/单机联调足够），未来接 Railway Postgres / Neon /
// PocketBase 时，只要实现同样的 Store 接口，在 main.go 里替换即可，游戏逻辑无需改动。
package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Account 表示一个玩家账号的持久化状态。
type Account struct {
	UID        string                 `json:"uid"`
	NickName   string                 `json:"nickName"`
	ServerData map[string]interface{} `json:"serverData,omitempty"`
	Progress   map[string]interface{} `json:"progress,omitempty"` // 背包/进度/抽卡记录等
	CreatedAt  time.Time              `json:"createdAt"`
	UpdatedAt  time.Time              `json:"updatedAt"`
}

// Store 是账号存储抽象。管理后台与游戏服都只依赖此接口。
type Store interface {
	LoadAccount(uid string) (*Account, bool)
	SaveAccount(acc *Account) error
	ListAccounts() []*Account
	UpsertProgress(uid, key string, value interface{}) error
	Stats() StoreStats
}

// StoreStats 供管理后台展示。
type StoreStats struct {
	AccountCount int    `json:"accountCount"`
	LoadedFrom   string `json:"loadedFrom"`
}

// MemoryStore 是并发安全的内存+本地 JSON 落盘实现（单机版默认）。
type MemoryStore struct {
	mu       sync.RWMutex
	dir      string
	accounts map[string]*Account
	pristine map[string]interface{} // 初始玩家模板 userstate.pristine.json
}

func NewMemoryStore(dir string) *MemoryStore {
	s := &MemoryStore{dir: dir, accounts: map[string]*Account{}}
	_ = os.MkdirAll(dir, 0o755)
	// 尝试加载初始模板
	if b, err := os.ReadFile(filepath.Join(dir, "userstate.pristine.json")); err == nil {
		_ = json.Unmarshal(b, &s.pristine)
	}
	// 加载已落盘账号
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".json" || e.Name() == "userstate.pristine.json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var acc Account
		if json.Unmarshal(b, &acc) == nil && acc.UID != "" {
			s.accounts[acc.UID] = &acc
		}
	}
	return s
}

// SetPristine 允许游戏服把 mockcfg 里的初始状态注入模板（便于新账号初始化）。
func (s *MemoryStore) SetPristine(p map[string]interface{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pristine = p
}

func (s *MemoryStore) LoadAccount(uid string) (*Account, bool) {
	s.mu.RLock()
	acc, ok := s.accounts[uid]
	s.mu.RUnlock()
	if ok {
		return acc, true
	}
	// 新账号：用 pristine 模板初始化
	acc = &Account{
		UID:       uid,
		Progress:  cloneMap(s.pristine),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	if nick, ok := s.pristine["nickName"].(string); ok {
		acc.NickName = nick
	}
	_ = s.SaveAccount(acc)
	return acc, false
}

func (s *MemoryStore) SaveAccount(acc *Account) error {
	s.mu.Lock()
	acc.UpdatedAt = time.Now()
	s.accounts[acc.UID] = acc
	s.mu.Unlock()
	// 落盘
	b, err := json.MarshalIndent(acc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, "acct_"+sanitize(acc.UID)+".json"), b, 0o644)
}

func (s *MemoryStore) ListAccounts() []*Account {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Account, 0, len(s.accounts))
	for _, a := range s.accounts {
		out = append(out, a)
	}
	return out
}

func (s *MemoryStore) UpsertProgress(uid, key string, value interface{}) error {
	acc, _ := s.LoadAccount(uid)
	s.mu.Lock()
	if acc.Progress == nil {
		acc.Progress = map[string]interface{}{}
	}
	acc.Progress[key] = value
	s.mu.Unlock()
	return s.SaveAccount(acc)
}

func (s *MemoryStore) Stats() StoreStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return StoreStats{AccountCount: len(s.accounts), LoadedFrom: s.dir}
}

func cloneMap(m map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func sanitize(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			out = append(out, c)
		}
	}
	return string(out)
}
