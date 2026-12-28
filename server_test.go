package main

// Run with: go test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newSite(t *testing.T, setupTime time.Duration) (http.Handler, *FakeCloud) {
	t.Helper()
	cloud := NewFakeCloud()
	cloud.SetupTime = setupTime
	site := (&Site{cloud: cloud}).Routes()
	return withSession(site, signInTestCustomer(t, site, "alice")), cloud
}

func submitForm(site http.Handler, name, plan, system string) *httptest.ResponseRecorder {
	form := url.Values{"name": {name}, "plan": {plan}, "os": {system}}
	r := httptest.NewRequest("POST", "/servers/new", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	site.ServeHTTP(w, r)
	return w
}

// getStatus reads the status of the server that the form redirected to.
func getStatus(t *testing.T, site http.Handler, response *httptest.ResponseRecorder) Server {
	t.Helper()
	if response.Code != http.StatusSeeOther {
		t.Fatalf("form was not accepted: %d", response.Code)
	}
	address := strings.Replace(response.Header().Get("Location"), "/setup", "/status", 1)
	w := httptest.NewRecorder()
	site.ServeHTTP(w, httptest.NewRequest("GET", address, nil))
	var s Server
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatalf("could not read status (%d): %v", w.Code, err)
	}
	return s
}

func TestSubmittingFormSetsUpServer(t *testing.T) {
	site, _ := newSite(t, 0)
	s := getStatus(t, site, submitForm(site, "web-1", "small", "cirros"))
	if s.Name != "web-1" || s.Status != "ACTIVE" || s.IP == "" {
		t.Errorf("unexpected server: %+v", s)
	}
}

func TestStatusIsBuildUntilSetupFinishes(t *testing.T) {
	site, _ := newSite(t, time.Hour)
	s := getStatus(t, site, submitForm(site, "web-1", "medium", "ubuntu"))
	if s.Status != "BUILD" {
		t.Errorf("status is %q, want BUILD", s.Status)
	}
}

func TestInvalidFormCreatesNoServer(t *testing.T) {
	site, cloud := newSite(t, 0)
	for _, f := range [][3]string{
		{"", "small", "cirros"},
		{"1web", "small", "cirros"},
		{"çok güzel", "small", "cirros"},
		{strings.Repeat("a", 31), "small", "cirros"},
		{"web-1", "huge", "cirros"},
		{"web-1", "small", "windows"},
	} {
		if w := submitForm(site, f[0], f[1], f[2]); w.Code != http.StatusBadRequest {
			t.Errorf("%q was accepted: %d", f, w.Code)
		}
	}
	if len(cloud.servers) != 0 {
		t.Errorf("%d servers were created", len(cloud.servers))
	}
}

func TestQuotaErrorIsShownInForm(t *testing.T) {
	site, _ := newSite(t, 0)
	page := submitForm(site, "quota-1", "small", "cirros").Body.String()
	if !strings.Contains(page, "reached your server quota") || !strings.Contains(page, `value="quota-1"`) {
		t.Error("the quota message or the entered name is missing from the page")
	}
}

func TestTooSmallPlanIsShownInForm(t *testing.T) {
	site, _ := newSite(t, 0)
	w := submitForm(site, "big-1", "small", "cirros")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), errPlanTooSmall.Error()) {
		t.Errorf("the plan error is missing from the page: HTTP %d", w.Code)
	}
	if w := submitForm(site, "big-1", "medium", "cirros"); w.Code != http.StatusSeeOther {
		t.Errorf("the larger plan was not accepted: HTTP %d", w.Code)
	}
}

func TestSetupErrorIsReported(t *testing.T) {
	site, _ := newSite(t, 0)
	s := getStatus(t, site, submitForm(site, "fail-1", "small", "cirros"))
	if s.Status != "ERROR" || !strings.Contains(s.Error, "enough room") {
		t.Errorf("unexpected server: %+v", s)
	}
}

func TestServerOfAnotherProjectIsHidden(t *testing.T) {
	cloud := NewFakeCloud()
	id, _ := cloud.CreateServer(t.Context(), "alice", ServerRequest{Name: "web-1"})
	if _, err := cloud.GetServer(t.Context(), "bob", id); !errors.Is(err, ErrNotFound) {
		t.Errorf("another project's server is visible: %v", err)
	}
}
