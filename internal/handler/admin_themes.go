package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"lumeidc/internal/repo"
	"lumeidc/internal/service"
)

// ThemeInfo 描述一套前台模板。
type ThemeInfo struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Author      string `json:"author"`
	Version     string `json:"version"`
	Active      bool   `json:"active"`
}

// themeMeta theme.json 的可选元信息。
type themeMeta struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Author      string `json:"author"`
	Version     string `json:"version"`
}

// validThemeKey 模板目录 key 只允许安全字符，禁止路径穿越。
func validThemeKey(key string) bool {
	if key == "" || len(key) > 64 {
		return false
	}
	for _, c := range key {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// listThemes 扫描 dist/themes/ 列出可用模板（含 theme.json 元信息）。
func listThemes(dist fs.FS) ([]ThemeInfo, error) {
	entries, err := fs.ReadDir(dist, "themes")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var list []ThemeInfo
	for _, e := range entries {
		if !e.IsDir() || !validThemeKey(e.Name()) {
			continue
		}
		key := e.Name()
		if _, err := fs.Stat(dist, "themes/"+key+"/index.html"); err != nil {
			continue // 无入口文件，不是有效模板
		}
		t := ThemeInfo{Key: key, Name: key}
		if raw, err := fs.ReadFile(dist, "themes/"+key+"/theme.json"); err == nil {
			var m themeMeta
			if json.Unmarshal(raw, &m) == nil {
				if m.Name != "" {
					t.Name = m.Name
				}
				t.Description, t.Author, t.Version = m.Description, m.Author, m.Version
			}
		}
		list = append(list, t)
	}
	return list, nil
}

// themeKeyCache 按 Settings 实例缓存当前模板键：SPA 文档每次导航都会调用
// activeThemeKey，模板只在后台切换时变化，避免每次请求查 settings 表。
// 读取不持锁查库，回填前校验版本，防止切换前的在途读取把旧键写回缓存；
// TTL 兜底多实例部署时其他实例的缓存。
const themeKeyCacheTTL = 30 * time.Second

type themeCacheEntry struct {
	key     string
	expires time.Time
}

var themeKeyCache = struct {
	mu       sync.Mutex
	entries  map[*repo.Settings]themeCacheEntry
	versions map[*repo.Settings]uint64
}{
	entries:  map[*repo.Settings]themeCacheEntry{},
	versions: map[*repo.Settings]uint64{},
}

func cachedThemeKey(ctx context.Context, settings *repo.Settings) string {
	themeKeyCache.mu.Lock()
	if e, ok := themeKeyCache.entries[settings]; ok && time.Now().Before(e.expires) {
		themeKeyCache.mu.Unlock()
		return e.key
	}
	version := themeKeyCache.versions[settings]
	themeKeyCache.mu.Unlock()

	key, err := settings.Get(ctx, service.KeySiteTheme)

	themeKeyCache.mu.Lock()
	defer themeKeyCache.mu.Unlock()
	if themeKeyCache.versions[settings] != version {
		// 读取期间发生切换：本次响应按读取结果返回，但不把旧值写回缓存。
		if err == nil && validThemeKey(key) {
			return key
		}
		return "default"
	}
	switch {
	case err == nil && validThemeKey(key):
		themeKeyCache.entries[settings] = themeCacheEntry{key: key, expires: time.Now().Add(themeKeyCacheTTL)}
		return key
	case err == nil || errors.Is(err, sql.ErrNoRows):
		// 未设置或值非法都回退 default，并缓存避免每次请求查库。
		themeKeyCache.entries[settings] = themeCacheEntry{key: "default", expires: time.Now().Add(themeKeyCacheTTL)}
		return "default"
	default:
		// 临时查询错误不缓存，下次请求重试。
		return ""
	}
}

func invalidateThemeKey(settings *repo.Settings) {
	themeKeyCache.mu.Lock()
	delete(themeKeyCache.entries, settings)
	themeKeyCache.versions[settings]++
	themeKeyCache.mu.Unlock()
}

// activeThemeKey 读当前激活模板，校验合法性并回退 default。
func activeThemeKey(r *http.Request, settings *repo.Settings, dist fs.FS) string {
	key := ""
	if settings != nil {
		key = cachedThemeKey(r.Context(), settings)
	}
	if !validThemeKey(key) {
		return "default"
	}
	if _, err := fs.Stat(dist, "themes/"+key+"/index.html"); err != nil {
		return "default"
	}
	return key
}

// themesListCtx GET /admin/themes：模板列表 + 当前激活。
func (a *Admin) themesListCtx(w http.ResponseWriter, r *http.Request) {
	if !a.require(w, r) {
		return
	}
	dist, err := webUIDist()
	if err != nil {
		writeJSON(w, map[string]any{"ok": 0, "msg": "前端资源未构建"})
		return
	}
	list, err := listThemes(dist)
	if err != nil {
		writeJSON(w, map[string]any{"ok": 0, "msg": "读取模板列表失败"})
		return
	}
	if list == nil {
		list = []ThemeInfo{}
	}
	active := activeThemeKey(r, a.Settings, dist)
	for i := range list {
		list[i].Active = list[i].Key == active
	}
	writeJSON(w, map[string]any{"ok": 1, "themes": list})
}

// themeSwitchCtx POST /admin/themes/switch：切换前台模板。
func (a *Admin) themeSwitchCtx(w http.ResponseWriter, r *http.Request) {
	if !a.require(w, r) {
		return
	}
	key := strings.TrimSpace(jsonVals(r)["key"])
	if !validThemeKey(key) {
		writeJSON(w, map[string]any{"ok": 0, "msg": "模板标识不合法"})
		return
	}
	dist, err := webUIDist()
	if err != nil {
		writeJSON(w, map[string]any{"ok": 0, "msg": "前端资源未构建"})
		return
	}
	if _, err := fs.Stat(dist, "themes/"+key+"/index.html"); err != nil {
		writeJSON(w, map[string]any{"ok": 0, "msg": "模板不存在"})
		return
	}
	if err := a.Settings.Set(r.Context(), service.KeySiteTheme, key); err != nil {
		writeJSON(w, map[string]any{"ok": 0, "msg": "保存失败，请稍后重试"})
		return
	}
	invalidateThemeKey(a.Settings)
	writeJSON(w, map[string]any{"ok": 1})
}

// themePreviewCtx GET /admin/themes/{key}/preview：模板预览图。
func (a *Admin) themePreviewCtx(w http.ResponseWriter, r *http.Request) {
	if !a.require(w, r) {
		return
	}
	key := r.PathValue("key")
	if !validThemeKey(key) {
		http.NotFound(w, r)
		return
	}
	dist, err := webUIDist()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p := "themes/" + key + "/theme.png"
	if _, err := fs.Stat(dist, p); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFileFS(w, r, dist, p)
}
