package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smallgo/server/user"
)

// 网关域上账密登录必须种 HttpOnly 会话 Cookie。
//
// 这是在 arm64 飞牛真机上暴露出来的缺陷：登录接口返回 200，
// 但紧接着的 /api/reminder/* 全是 401，用户卡在登录页。根因是网关域不能带
// 应用自己的 Authorization（接入层会回 "invalid token"），会话只能靠 Cookie
// 维持，而登录/注册当时没有种它。
func TestGatewayLoginSetsSessionCookie(t *testing.T) {
	r, db := setupFnOSTestRouter(t)
	_ = db

	w := doFnOSJSON(r, http.MethodPost, "/app/techfunway-reminders/api/auth/register", "1000", "nas-admin",
		map[string]string{"username": "cookieadmin", "password": "Admin12345"})
	if w.Code != http.StatusOK {
		t.Fatalf("register status = %d body %s", w.Code, w.Body.String())
	}

	var found *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "token" {
			found = c
		}
	}
	if found == nil {
		t.Fatalf("gateway register must set the session cookie, got %v", w.Result().Cookies())
	}
	if !found.HttpOnly {
		t.Fatal("session cookie must be HttpOnly")
	}
	if found.Path != "/app/techfunway-reminders" {
		t.Fatalf("cookie path = %q, want the gateway prefix", found.Path)
	}
	if found.Value == "" {
		t.Fatal("session cookie must carry the JWT")
	}

	// 只带这个 Cookie（不带 Authorization）必须能通过鉴权。
	req := httptest.NewRequest(http.MethodGet, "/app/techfunway-reminders/api/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: found.Value})
	req = req.WithContext(user.MarkFnOSGateway(req.Context()))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cookie-only auth status = %d body %s", rec.Code, rec.Body.String())
	}
}

// 登录同样要种 Cookie：用户在已初始化的设备上直接登录，走的是这条路径。
func TestGatewayLoginSetsSessionCookieAfterRegister(t *testing.T) {
	r, _ := setupFnOSTestRouter(t)

	register := doFnOSJSON(r, http.MethodPost, "/app/techfunway-reminders/api/auth/register", "1001", "nas-user",
		map[string]string{"username": "cookielogin", "password": "Admin12345"})
	if register.Code != http.StatusOK {
		t.Fatalf("register status = %d", register.Code)
	}

	w := doFnOSJSON(r, http.MethodPost, "/app/techfunway-reminders/api/auth/login", "", "",
		map[string]string{"username": "cookielogin", "password": "Admin12345"})
	if w.Code != http.StatusOK {
		t.Fatalf("login status = %d body %s", w.Code, w.Body.String())
	}
	var token string
	for _, c := range w.Result().Cookies() {
		if c.Name == "token" {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatalf("gateway login must set the session cookie, got %v", w.Result().Cookies())
	}
}

// 退出登录必须清掉 Cookie，否则刷新又会被它认回去（「退不掉」）。
func TestGatewayLogoutClearsSessionCookie(t *testing.T) {
	r, _ := setupFnOSTestRouter(t)

	register := doFnOSJSON(r, http.MethodPost, "/app/techfunway-reminders/api/auth/register", "1002", "nas-x",
		map[string]string{"username": "cookielogout", "password": "Admin12345"})
	if register.Code != http.StatusOK {
		t.Fatalf("register status = %d", register.Code)
	}
	var token string
	for _, c := range register.Result().Cookies() {
		if c.Name == "token" {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatal("register must set the session cookie")
	}

	req := httptest.NewRequest(http.MethodPost, "/app/techfunway-reminders/api/auth/logout", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "token", Value: token})
	req = req.WithContext(user.MarkFnOSGateway(req.Context()))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout status = %d body %s", rec.Code, rec.Body.String())
	}
	var cleared bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == "token" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("logout must clear the session cookie, got %v", rec.Result().Cookies())
	}
}
