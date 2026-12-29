package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func request(site http.Handler, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	site.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

// createTestServer returns the address of the new server, such as /servers/ABC.
func createTestServer(t *testing.T, site http.Handler, name string) string {
	t.Helper()
	response := submitForm(site, name, "small", "cirros")
	if response.Code != http.StatusSeeOther {
		t.Fatalf("could not create %s: HTTP %d", name, response.Code)
	}
	return strings.TrimSuffix(response.Header().Get("Location"), "/setup")
}

func expectPage(t *testing.T, w *httptest.ResponseRecorder, code int, present, absent []string) {
	t.Helper()
	if w.Code != code {
		t.Errorf("got HTTP %d, want %d", w.Code, code)
	}
	for _, text := range present {
		if !strings.Contains(w.Body.String(), text) {
			t.Errorf("%q is missing from the page", text)
		}
	}
	for _, text := range absent {
		if strings.Contains(w.Body.String(), text) {
			t.Errorf("%q should not be on the page", text)
		}
	}
}

func TestServerCanBeStoppedStartedAndDeleted(t *testing.T) {
	site, _ := newSite(t, 0)
	expectPage(t, request(site, "GET", "/servers"), 200, []string{"do not have any servers"}, nil)
	server := createTestServer(t, site, "web-1")
	expectPage(t, request(site, "GET", "/servers"), 200,
		[]string{"web-1", "Running", "192.168.233.10", server + "/stop", server + "/delete"}, []string{server + "/start"})

	for _, step := range []struct {
		action          string
		present, absent []string
	}{
		{"/stop", []string{"Stopped", server + "/start"}, []string{server + "/stop"}},
		{"/start", []string{"Running", server + "/stop"}, []string{server + "/start"}},
		{"/delete", []string{"do not have any servers"}, []string{"web-1"}},
	} {
		w := request(site, "POST", server+step.action)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/servers" {
			t.Fatalf("%s returned HTTP %d", step.action, w.Code)
		}
		expectPage(t, request(site, "GET", "/servers"), 200, step.present, step.absent)
	}
}

func TestActionThatDoesNotFitTheStateIsExplained(t *testing.T) {
	site, _ := newSite(t, 0)
	server := createTestServer(t, site, "web-1")
	expectPage(t, request(site, "POST", server+"/start"), http.StatusConflict,
		[]string{errWrongState.Error(), "web-1"}, nil)
}

func TestCustomersCannotSeeOrChangeEachOthersServers(t *testing.T) {
	cloud := NewFakeCloud()
	cloud.SetupTime = 0
	site := (&Site{cloud: cloud}).Routes()
	alice := withSession(site, signInTestCustomer(t, site, "alice"))
	bob := withSession(site, signInTestCustomer(t, site, "bob"))
	server := createTestServer(t, alice, "alice-web")

	expectPage(t, request(bob, "GET", "/servers"), 200, nil, []string{"alice-web"})
	for _, action := range []string{"/stop", "/start", "/delete"} {
		expectPage(t, request(bob, "POST", server+action), http.StatusNotFound,
			[]string{ErrNotFound.Error()}, []string{"alice-web"})
	}
	expectPage(t, request(alice, "GET", "/servers"), 200, []string{"alice-web", "Running"}, nil)
}

func TestMyServersRequiresLogin(t *testing.T) {
	cloud := NewFakeCloud()
	site := (&Site{cloud: cloud}).Routes()
	id, _ := cloud.CreateServer(t.Context(), "alice", webServer)
	for _, target := range [][2]string{{"GET", "/servers"}, {"POST", "/servers/" + id + "/delete"}} {
		w := request(site, target[0], target[1])
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
			t.Errorf("logged-out %v returned HTTP %d", target, w.Code)
		}
	}
	if len(cloud.servers) != 1 {
		t.Error("a logged-out visitor deleted a server")
	}
}

func TestFailedServerIsListedAndDeletingItFreesTheQuota(t *testing.T) {
	site, _ := newSite(t, 0)
	failed := createTestServer(t, site, "fail-1")
	createTestServer(t, site, "web-1")
	expectPage(t, request(site, "GET", "/servers"), 200,
		[]string{"Failed", "enough room", "using 2 of 2"}, []string{failed + "/start", failed + "/stop"})
	request(site, "POST", failed+"/delete")
	createTestServer(t, site, "web-2")
}

func TestListRefreshesOnlyDuringAChange(t *testing.T) {
	site, _ := newSite(t, time.Hour)
	createTestServer(t, site, "web-1")
	expectPage(t, request(site, "GET", "/servers"), 200, []string{"Setting up", "setTimeout"}, []string{"/stop"})
	site, _ = newSite(t, 0)
	createTestServer(t, site, "web-1")
	expectPage(t, request(site, "GET", "/servers"), 200, []string{"Running"}, []string{"setTimeout"})
}

func TestServerLabels(t *testing.T) {
	for _, test := range []struct {
		status, task, label     string
		busy, start, stop, dele bool
	}{
		{"BUILD", "spawning", "Setting up", true, false, false, true},
		{"ACTIVE", "", "Running", false, false, true, true},
		{"ACTIVE", "powering-off", "Stopping", true, false, false, true},
		{"SHUTOFF", "", "Stopped", false, true, false, true},
		{"SHUTOFF", "powering-on", "Starting", true, false, false, true},
		{"ACTIVE", "deleting", "Deleting", true, false, false, false},
		{"ERROR", "", "Failed", false, false, false, true},
		{"PAUSED", "", "PAUSED", false, false, false, true},
	} {
		s := Server{Status: test.status, Task: test.task}
		if s.Label() != test.label || s.Busy() != test.busy || s.CanStart() != test.start ||
			s.CanStop() != test.stop || s.CanDelete() != test.dele {
			t.Errorf("%s/%s: label %q, busy %v, start %v, stop %v, delete %v", test.status, test.task,
				s.Label(), s.Busy(), s.CanStart(), s.CanStop(), s.CanDelete())
		}
	}
}

func TestOpenStackListsOnlyTheCustomersServers(t *testing.T) {
	cloud := mockOpenStack(t, []openStackExchange{
		connectExchange,
		{"GET", "/v2.1/servers/detail", 200, "", `{"servers":[
			{"id":"s1","name":"web-1","tenant_id":"customer-project","status":"ACTIVE","OS-EXT-STS:task_state":"powering-off","addresses":{"shared":[{"version":4,"addr":"192.168.233.55"}]}},
			{"id":"s2","name":"foreign","tenant_id":"other-project","status":"ACTIVE"},
			{"id":"s3","name":"web-2","tenant_id":"customer-project","status":"ERROR","fault":{"code":500,"message":"No valid host was found."}}]}`},
		{"GET", "/v2.1/servers/detail", 500, "", `{}`},
	})
	list, err := cloud.ListServers(t.Context(), "customer-project")
	if err != nil || len(list) != 2 ||
		list[0] != (Server{ID: "s1", Name: "web-1", Status: "ACTIVE", Task: "powering-off", IP: "192.168.233.55"}) ||
		list[1] != (Server{ID: "s3", Name: "web-2", Status: "ERROR", Error: setupError("No valid host was found.")}) {
		t.Errorf("unexpected list %+v, error %v", list, err)
	}
	if _, err := cloud.ListServers(t.Context(), "customer-project"); err != errGeneral {
		t.Errorf("failed list returned error %v", err)
	}
}

func TestOpenStackServerActions(t *testing.T) {
	const path = "/v2.1/servers/s1"
	own := openStackExchange{"GET", path, 200, "", `{"server":{"id":"s1","tenant_id":"customer-project","status":"ACTIVE"}}`}
	foreign := openStackExchange{"GET", path, 200, "", `{"server":{"id":"s1","tenant_id":"other-project","status":"ACTIVE"}}`}
	for _, test := range []struct {
		name      string
		action    func(*OpenStackCloud) error
		exchanges []openStackExchange
		want      error
	}{
		{"stop", stopS1, []openStackExchange{own, {"POST", path + "/action", 202, `{"os-stop":null}`, ""}}, nil},
		{"start", startS1, []openStackExchange{own, {"POST", path + "/action", 202, `{"os-start":null}`, ""}}, nil},
		{"delete", deleteS1, []openStackExchange{own, {"DELETE", path, 204, "", ""}}, nil},
		{"wrong state", stopS1, []openStackExchange{own, {"POST", path + "/action", 409, "", `{}`}}, errWrongState},
		{"already deleted", deleteS1, []openStackExchange{own, {"DELETE", path, 404, "", `{}`}}, ErrNotFound},
		{"nova failure", deleteS1, []openStackExchange{own, {"DELETE", path, 500, "", `{}`}}, errGeneral},
		// The mock fails the test if a change is sent after the ownership check.
		{"foreign stop", stopS1, []openStackExchange{foreign}, ErrNotFound},
		{"foreign start", startS1, []openStackExchange{foreign}, ErrNotFound},
		{"foreign delete", deleteS1, []openStackExchange{foreign}, ErrNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			cloud := mockOpenStack(t, append([]openStackExchange{connectExchange}, test.exchanges...))
			if err := test.action(cloud); err != test.want {
				t.Errorf("got %v, want %v", err, test.want)
			}
		})
	}
}

func stopS1(c *OpenStackCloud) error {
	return c.StopServer(context.Background(), "customer-project", "s1")
}
func startS1(c *OpenStackCloud) error {
	return c.StartServer(context.Background(), "customer-project", "s1")
}
func deleteS1(c *OpenStackCloud) error {
	return c.DeleteServer(context.Background(), "customer-project", "s1")
}
