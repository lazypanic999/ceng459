package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const testPassword = "customer-test-password"

func accountRequest(site http.Handler, path, username, password, confirmation string) *httptest.ResponseRecorder {
	form := url.Values{"username": {username}, "password": {password}, "confirm_password": {confirmation}}
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	site.ServeHTTP(w, r)
	return w
}

func signupTestCustomer(t *testing.T, site http.Handler, username string) {
	t.Helper()
	response := accountRequest(site, "/signup", username, testPassword, testPassword)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/login?created=1" {
		t.Fatalf("signup failed: status %d, location %q", response.Code, response.Header().Get("Location"))
	}
}

func signInTestCustomer(t *testing.T, site http.Handler, username string) *http.Cookie {
	t.Helper()
	signupTestCustomer(t, site, username)
	response := accountRequest(site, "/login", username, testPassword, "")
	cookies := response.Result().Cookies()
	if response.Code != http.StatusSeeOther || len(cookies) != 1 || !cookies[0].HttpOnly ||
		cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("login failed to set the session cookie: HTTP %d", response.Code)
	}
	return cookies[0]
}

func withSession(site http.Handler, cookie *http.Cookie) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(cookie)
		site.ServeHTTP(w, r)
	})
}

func TestAccountFormsAndCredentials(t *testing.T) {
	site := (&Site{cloud: NewFakeCloud()}).Routes()
	for _, path := range []string{"/signup", "/login"} {
		w := httptest.NewRecorder()
		site.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `type="password"`) {
			t.Errorf("%s did not render a password form: HTTP %d", path, w.Code)
		}
	}
	if response := accountRequest(site, "/signup", "alice", testPassword, "mismatched"); response.Code != http.StatusBadRequest {
		t.Errorf("mismatched signup passwords returned HTTP %d", response.Code)
	}
	signupTestCustomer(t, site, "Alice")
	if response := accountRequest(site, "/signup", "alice", testPassword, testPassword); response.Code != http.StatusConflict {
		t.Errorf("duplicate signup returned HTTP %d", response.Code)
	}
	if response := accountRequest(site, "/login", "alice", "incorrect password", ""); response.Code != http.StatusUnauthorized || len(response.Result().Cookies()) != 0 {
		t.Errorf("wrong credentials returned HTTP %d and %d cookies", response.Code, len(response.Result().Cookies()))
	}
}

func TestSessionsProtectServerRoutes(t *testing.T) {
	site := (&Site{cloud: NewFakeCloud()}).Routes()
	for _, path := range []string{"/servers/new", "/servers/example/setup"} {
		w := httptest.NewRecorder()
		site.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
			t.Errorf("logged-out GET %s returned HTTP %d and location %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	if got := submitForm(site, "web-1", "small", "cirros"); got.Header().Get("Location") != "/login" {
		t.Errorf("logged-out POST redirected to %q", got.Header().Get("Location"))
	}

	cookie := signInTestCustomer(t, site, "alice")
	session := withSession(site, cookie)
	w := httptest.NewRecorder()
	session.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/servers/new", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Signed in as alice") {
		t.Fatalf("valid session did not see the server form: HTTP %d", w.Code)
	}
	w = httptest.NewRecorder()
	session.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/logout", nil))
	if w.Code != http.StatusSeeOther || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatalf("logout did not expire the session cookie: HTTP %d", w.Code)
	}
	w = httptest.NewRecorder()
	session.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/servers/example/status", nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("using a signed-out session returned HTTP %d", w.Code)
	}
}

func TestCustomersHaveSeparateServersAndQuotas(t *testing.T) {
	site := (&Site{cloud: NewFakeCloud()}).Routes()
	alice := withSession(site, signInTestCustomer(t, site, "alice"))
	bob := withSession(site, signInTestCustomer(t, site, "bob"))
	first := submitForm(alice, "web-1", "small", "cirros")
	second := submitForm(alice, "fail-2", "small", "cirros")
	if first.Code != http.StatusSeeOther || second.Code != http.StatusSeeOther {
		t.Fatalf("could not create the first two servers: HTTP %d, %d", first.Code, second.Code)
	}
	if response := submitForm(alice, "web-3", "small", "cirros"); response.Code != http.StatusConflict ||
		!strings.Contains(response.Body.String(), "reached your server quota") {
		t.Fatal("the third server should hit the quota")
	}
	if response := submitForm(bob, "web-1", "small", "cirros"); response.Code != http.StatusSeeOther {
		t.Errorf("Alice's servers affected Bob's quota: HTTP %d", response.Code)
	}
	statusPath := strings.Replace(first.Header().Get("Location"), "/setup", "/status", 1)
	w := httptest.NewRecorder()
	bob.ServeHTTP(w, httptest.NewRequest(http.MethodGet, statusPath, nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("Bob could see Alice's server status: HTTP %d", w.Code)
	}
}
