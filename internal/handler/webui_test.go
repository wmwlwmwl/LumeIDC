package handler

import (
	"encoding/base64"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lumeidc/internal/config"
	"lumeidc/internal/middleware"
)

func testStore(t *testing.T) *middleware.Store {
	t.Helper()
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	s, err := middleware.NewStore(&config.Config{SecretKey: key})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return s
}

// TestWebUIRegistrationNoConflict 确保 SPA 兜底路由与现有 SSR 路由共存不 panic
// （ServeMux 会拒绝相互重叠的具名模式；不同方法可重叠）。
func TestWebUIRegistrationNoConflict(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /products", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("SSR-products")) })
	mux.HandleFunc("POST /products", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(405) })
	RegisterWebUI(mux, nil) // 若模式冲突会在此 panic
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	_ = mux
}

// TestWebUISpecificRouteWins 具体 SSR 路由优先于 SPA 兜底。
func TestWebUISpecificRouteWins(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /products", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("SSR-products")) })
	RegisterWebUI(mux, nil)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/products", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "SSR-products" {
		t.Fatalf("specific SSR route must win, got code=%d body=%q", rec.Code, rec.Body.String())
	}
}

// TestWebUISPAFallbackKnownRoute 未匹配的 GET 落到 SPA 文档（存在 dist 构建时）。
func TestWebUISPAFallbackKnownRoute(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /products", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("SSR-products")) })
	RegisterWebUI(mux, nil)

	// dist 构建产物存在：兜底应返回默认模板 index.html 文档。
	if _, err := fs.Stat(webUIFS, "webui/dist/themes/default/index.html"); err != nil {
		t.Skip("webui/dist 未构建，跳过 SPA 兜底断言")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/some/unknown", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<div id="app">`) {
		t.Fatalf("SPA fallback expected index.html, got code=%d body=%q", rec.Code, rec.Body.String())
	}
}

// TestSpaOwned SPA 接管路径白名单：已迁移路径接管，SSR 专属路径必须保留。
func TestSpaOwned(t *testing.T) {
	owned := []string{"/", "/cart", "/services", "/notifications", "/user",
		"/user/recharge", "/user/invoices", "/user/password", "/user/profile",
		"/login", "/register", "/user/verification",
		"/buy/20", "/pay/12", "/services/12", "/services/12/upgrade", "/services/12/console"}
	for _, p := range owned {
		if !spaOwned(p) {
			t.Errorf("spaOwned(%q) = false, want true", p)
		}
	}
	// 必须保留 SSR 的路径（服务子路径/回调）
	notOwned := []string{
		"/services/1/module/nat", "/services/1/chart", "/services/1/vnc-ws",
		"/pay/notify", "/pay/qr", "/pay/12/status",
		"/install", "/admin/users", "/lumeidc/login", "/services/abc"}
	for _, p := range notOwned {
		if spaOwned(p) {
			t.Errorf("spaOwned(%q) = true, want false（该路径必须由 SSR 承载）", p)
		}
	}
}

// TestSPAGate 导航命中接管路径时返回 SPA 外壳；API 请求与未迁移路径透传。
func TestSPAGate(t *testing.T) {
	if _, err := fs.Stat(webUIFS, "webui/dist/themes/default/index.html"); err != nil {
		t.Skip("webui/dist 未构建，SPAGate 不生效")
	}
	reached := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.Write([]byte("SSR"))
	})
	h := SPAGate(next, nil)

	// 1) 浏览器导航 → SPA 外壳
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/cart", nil)
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	h.ServeHTTP(rec, r)
	if reached || !strings.Contains(rec.Body.String(), `<div id="app">`) {
		t.Fatalf("导航 /cart 应返回 SPA 外壳，reached=%v body=%q", reached, rec.Body.String())
	}

	// 2) API 请求（Accept: json）→ 透传
	reached = false
	rec = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/cart", nil)
	r.Header.Set("Accept", "application/json")
	h.ServeHTTP(rec, r)
	if !reached {
		t.Fatal("API 请求应透传给下游（JSON 处理）")
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept") {
		t.Fatalf("响应应带 Vary: Accept，实际 %q", rec.Header().Get("Vary"))
	}

	// 2.1) 浏览器导航即使 Accept 被改写为 json，也返回 SPA 外壳
	reached = false
	rec = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Sec-Fetch-Dest", "document")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	h.ServeHTTP(rec, r)
	if reached || !strings.Contains(rec.Body.String(), `<div id="app">`) {
		t.Fatalf("浏览器导航应返回 SPA 外壳，reached=%v body=%q", reached, rec.Body.String())
	}

	// 3) 未接管路径（SSR 专属）→ 透传
	reached = false
	rec = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/services/1/chart", nil)
	r.Header.Set("Accept", "text/html")
	h.ServeHTTP(rec, r)
	if !reached {
		t.Fatal("未接管路径应透传给 SSR")
	}
}

// TestSPAGateAdminEntry 后台 SPA 入口：/admin 与 /admin/login 导航返回 admin.html；
// 后台其它子路径（SSR 表单/API）与 JSON 请求透传。
func TestSPAGateAdminEntry(t *testing.T) {
	if _, err := fs.Stat(webUIFS, "webui/dist/admin.html"); err != nil {
		t.Skip("webui/dist 未构建，SPAGate 不生效")
	}
	reached := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.Write([]byte("SSR"))
	})
	h := SPAGate(next, nil)

	// 1) /admin 导航 → 后台 SPA 外壳
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/admin", nil)
	r.Header.Set("Accept", "text/html")
	h.ServeHTTP(rec, r)
	if reached || !strings.Contains(rec.Body.String(), "admin-app") {
		t.Fatalf("/admin 应返回 admin.html，reached=%v body=%q", reached, rec.Body.String())
	}

	// 2) /admin/login 导航 → 后台 SPA 外壳（Art 登录页，含图形验证码/TOTP）
	reached = false
	rec = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/admin/login", nil)
	r.Header.Set("Accept", "text/html")
	h.ServeHTTP(rec, r)
	if reached || !strings.Contains(rec.Body.String(), "admin-app") {
		t.Fatalf("/admin/login 应返回 admin.html，reached=%v body=%q", reached, rec.Body.String())
	}

	// 3) /admin/products（SSR 表单）→ 透传
	reached = false
	rec = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/admin/products", nil)
	r.Header.Set("Accept", "text/html")
	h.ServeHTTP(rec, r)
	if !reached {
		t.Fatal("/admin/products 应透传给 SSR")
	}

	// 4) /admin 的 JSON 请求（看板数据）→ 透传
	reached = false
	rec = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/admin", nil)
	r.Header.Set("Accept", "application/json")
	h.ServeHTTP(rec, r)
	if !reached {
		t.Fatal("/admin 的 JSON 请求应透传（看板 API）")
	}
}

func TestSessionBootstrapThroughMiddleware(t *testing.T) {
	store := testStore(t)
	deps := &Deps{PageStore: store, AdminStore: store}
	h := &Session{Deps: deps}
	mux := http.NewServeMux()
	h.Register(mux)
	handler := store.Middleware(mux)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/session", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("session code=%d body=%q", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"csrf"`, `"site"`, `"admin":{"path":"/admin","user":null}`, `"user":null`} {
		if !strings.Contains(body, want) {
			t.Fatalf("session bootstrap missing %s in %q", want, body)
		}
	}
	// 应下发会话 cookie，供后续写请求复用 CSRF 令牌
	var hasCookie bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == "lume_session" {
			hasCookie = true
		}
	}
	if !hasCookie {
		t.Fatal("expected lume_session cookie to be set")
	}
}

// TestSessionAdminPathVisibility 自定义后台路径是隐藏入口，不得经前台 /session
// 泄漏给匿名探测者；仅开发代理请求可拿到真实路径。
func TestSessionAdminPathVisibility(t *testing.T) {
	store := testStore(t)
	newSession := func() http.Handler {
		deps := &Deps{PageStore: store, AdminStore: store, AdminPathCfg: middleware.NewAdminPathConfig("wma")}
		h := &Session{Deps: deps}
		mux := http.NewServeMux()
		h.Register(mux)
		return mux
	}

	t.Run("生产匿名请求隐藏自定义路径", func(t *testing.T) {
		rec := httptest.NewRecorder()
		newSession().ServeHTTP(rec, httptest.NewRequest("GET", "/session", nil))
		if !strings.Contains(rec.Body.String(), `"admin":{"path":"","user":null}`) {
			t.Fatalf("自定义路径必须对匿名 /session 隐藏，got %s", rec.Body.String())
		}
	})

	t.Run("开发代理请求下发真实路径", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/session", nil)
		req.Header.Set(middleware.DevProxyHeader, "1")
		rec := httptest.NewRecorder()
		newSession().ServeHTTP(rec, req)
		if !strings.Contains(rec.Body.String(), `"path":"wma"`) {
			t.Fatalf("开发代理 /session 应下发真实路径，got %s", rec.Body.String())
		}
	})

	t.Run("默认路径无需隐藏", func(t *testing.T) {
		deps := &Deps{PageStore: store, AdminStore: store, AdminPathCfg: middleware.NewAdminPathConfig("")}
		h := &Session{Deps: deps}
		mux := http.NewServeMux()
		h.Register(mux)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/session", nil))
		if !strings.Contains(rec.Body.String(), `"path":"/admin"`) {
			t.Fatalf("默认 /admin 路径应始终下发，got %s", rec.Body.String())
		}
	})
}

// TestAdminPathJSONPassthrough 自定义后台路径改写器应跳过 application/json 响应，
// 避免改写 JSON body 中的 /admin 子串（SPA 时代新增端点依赖此行为）。
func TestAdminPathJSONPassthrough(t *testing.T) {
	store := testStore(t)
	deps := &Deps{PageStore: store, AdminStore: store, AdminPathCfg: middleware.NewAdminPathConfig("panel")}

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Write([]byte(`{"msg":"keep /admin as-is"}`))
	})
	handler := middleware.AdminPath(inner, deps.AdminPathCfg)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/panel/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if got := rec.Body.String(); !strings.Contains(got, "/admin") {
		t.Fatalf("JSON body must NOT be rewritten under custom admin path, got %q", got)
	}
}
