package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type openStackExchange struct {
	method, path string
	status       int
	request      string
	response     string
}

func TestOpenStackCustomerProvisioning(t *testing.T) {
	for _, name := range []string{"unified", "legacy", "rollback"} {
		t.Run(name, func(t *testing.T) {
			legacy := name == "legacy"
			scope := `"system":{"all":true}`
			if legacy {
				scope = `"project":{"id":"admin-project"}`
			}
			exchanges := []openStackExchange{
				{"POST", "/v3/auth/tokens", 201,
					`{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"admin","password":"test-admin-password","domain":{"id":"default"}}}},"scope":{` + scope + `}}}`,
					`{"token":{"user":{"id":"admin-user"},"catalog":[{"type":"compute","endpoints":[{"interface":"public","region":"RegionOne","url":"OS_URL/v2.1"}]}]}}`},
				{"GET", "/v3/roles?name=admin", 200, "", `{"roles":[{"name":"admin","id":"admin-role"}]}`},
				{"GET", "/v3/roles?name=member", 200, "", `{"roles":[{"name":"member","id":"member-role"}]}`},
			}
			if !legacy {
				exchanges = append(exchanges,
					openStackExchange{"GET", "/v3/services?name=nova&type=compute", 200, "", `{"services":[{"name":"nova","id":"nova-service"}]}`},
					openStackExchange{"GET", "/v3/registered_limits?resource_name=servers&service_id=nova-service", 200, "",
						`{"registered_limits":[{"service_id":"nova-service","region_id":"RegionOne","resource_name":"servers","default_limit":10}]}`},
				)
			}
			exchanges = append(exchanges,
				openStackExchange{"POST", "/v3/projects", 201, `{"project":{"name":"customer-alice","domain_id":"default"}}`, `{"project":{"id":"customer-project"}}`},
				openStackExchange{"PUT", "/v3/projects/customer-project/users/admin-user/roles/admin-role", 204, "", ""},
			)
			if legacy {
				exchanges = append(exchanges, openStackExchange{"PUT", "/v2.1/os-quota-sets/customer-project", 200,
					`{"quota_set":{"instances":2}}`, `{"quota_set":{"instances":2}}`})
			} else {
				exchanges = append(exchanges, openStackExchange{"POST", "/v3/limits", 201,
					`{"limits":[{"project_id":"customer-project","service_id":"nova-service","region_id":"RegionOne","resource_name":"servers","resource_limit":2}]}`,
					`{"limits":[{"id":"customer-limit"}]}`})
			}
			exchanges = append(exchanges, openStackExchange{"POST", "/v3/users", 201,
				`{"user":{"name":"customer-alice","domain_id":"default","default_project_id":"customer-project","password":"customer-test-password","enabled":false}}`,
				`{"user":{"id":"customer-user"}}`})
			if name == "rollback" {
				exchanges = append(exchanges,
					openStackExchange{"PUT", "/v3/projects/customer-project/users/customer-user/roles/member-role", 403, "", `{"error":{"message":"role grant failed"}}`},
					openStackExchange{"DELETE", "/v3/users/customer-user", 204, "", ""},
					openStackExchange{"DELETE", "/v3/limits/customer-limit", 204, "", ""},
					openStackExchange{"DELETE", "/v3/projects/customer-project", 204, "", ""},
				)
			} else {
				exchanges = append(exchanges,
					openStackExchange{"PUT", "/v3/projects/customer-project/users/customer-user/roles/member-role", 204, "", ""},
					openStackExchange{"PATCH", "/v3/users/customer-user", 200, `{"user":{"enabled":true}}`, `{"user":{"id":"customer-user","enabled":true}}`},
					openStackExchange{"POST", "/v3/auth/tokens", 201,
						`{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"customer-alice","password":"customer-test-password","domain":{"id":"default"}}}},"scope":{"project":{"name":"customer-alice","domain":{"id":"default"}}}}}`,
						`{"token":{"project":{"id":"customer-project","name":"customer-alice","domain":{"id":"default"}},"catalog":[]}}`},
					openStackExchange{"POST", "/v3/auth/tokens", 201,
						`{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"admin","password":"test-admin-password","domain":{"id":"default"}}}},"scope":{"project":{"id":"customer-project"}}}}`,
						`{"token":{"project":{"id":"customer-project"},"catalog":[{"type":"compute","endpoints":[{"interface":"public","region":"RegionOne","url":"OS_URL/v2.1"}]},{"type":"image","endpoints":[{"interface":"public","region":"RegionOne","url":"OS_URL/image/v2"}]},{"type":"network","endpoints":[{"interface":"public","region":"RegionOne","url":"OS_URL/network/v2.0"}]}]}}`},
					openStackExchange{"GET", "/v2.1/servers/customer-server", 200, "",
						`{"server":{"tenant_id":"customer-project","id":"customer-server","status":"ACTIVE"}}`},
					openStackExchange{"GET", "/v2.1/servers?limit=2", 200, "",
						`{"servers":[{"id":"customer-server"},{"id":"pending-server"}]}`},
				)
			}

			cloud := mockOpenStack(t, exchanges)
			cloud.unifiedQuotas = !legacy
			err := cloud.RegisterCustomer(t.Context(), "alice", testPassword)
			if name == "rollback" {
				if err == nil {
					t.Fatal("registration succeeded after a failed role grant")
				}
				return
			}
			if err != nil {
				t.Fatalf("registration failed: %v", err)
			}
			project, err := cloud.AuthenticateCustomer(t.Context(), "alice", testPassword)
			if project != "customer-project" || err != nil {
				t.Fatalf("login returned project %q, error %v", project, err)
			}
			server, err := cloud.GetServer(t.Context(), project, "customer-server")
			if server.Status != "ACTIVE" || err != nil {
				t.Fatalf("server lookup returned %+v, error %v", server, err)
			}
			if _, err := cloud.CreateServer(t.Context(), project, ServerRequest{Name: "third", Plan: "medium", OS: "cirros"}); err != errQuota {
				t.Fatalf("expected the app to reject a third server before submitting it to Nova, got %v", err)
			}
		})
	}
}

func mockOpenStack(t *testing.T, exchanges []openStackExchange) *OpenStackCloud {
	t.Helper()
	var mu sync.Mutex
	seen := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if seen >= len(exchanges) {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		want := exchanges[seen]
		seen++
		if r.Method != want.method || r.URL.RequestURI() != want.path {
			t.Errorf("request %d is %s %s, want %s %s", seen, r.Method, r.URL, want.method, want.path)
			http.NotFound(w, r)
			return
		}
		if want.request != "" {
			var actual, expected any
			if json.Unmarshal([]byte(want.request), &expected) != nil ||
				json.NewDecoder(r.Body).Decode(&actual) != nil || !reflect.DeepEqual(actual, expected) {
				t.Errorf("unexpected body for %s %s: %#v", r.Method, r.URL, actual)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Subject-Token", "test-token")
		w.WriteHeader(want.status)
		_, _ = w.Write([]byte(strings.ReplaceAll(want.response, "OS_URL", "http://"+r.Host)))
	}))
	t.Cleanup(func() {
		server.Close()
		mu.Lock()
		defer mu.Unlock()
		if seen != len(exchanges) {
			t.Errorf("saw %d OpenStack requests, want %d", seen, len(exchanges))
		}
	})

	config := `clouds:
  test-cloud:
    region_name: RegionOne
    auth:
      auth_url: ` + server.URL + `/v3
      username: admin
      password: test-admin-password
      user_domain_id: default
      project_id: admin-project
`
	path := filepath.Join(t.TempDir(), "clouds.yaml")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OS_CLIENT_CONFIG_FILE", path)
	return NewOpenStackCloud("test-cloud", "shared")
}
