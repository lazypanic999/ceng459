package main

import "testing"

// connectExchange is the login to the customer's project, which happens once per connection.
var connectExchange = openStackExchange{"POST", "/v3/auth/tokens", 201,
	`{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"admin","password":"test-admin-password","domain":{"id":"default"}}}},"scope":{"project":{"id":"customer-project"}}}}`,
	`{"token":{"project":{"id":"customer-project"},"catalog":[
		{"type":"compute","endpoints":[{"interface":"public","region":"RegionOne","url":"OS_URL/v2.1"}]},
		{"type":"image","endpoints":[{"interface":"public","region":"RegionOne","url":"OS_URL/image/v2"}]},
		{"type":"network","endpoints":[{"interface":"public","region":"RegionOne","url":"OS_URL/network/v2.0"}]}]}}`}

// createExchanges are the requests for one new server, ending with Nova's answer.
func createExchanges(status int, answer string) []openStackExchange {
	return []openStackExchange{
		connectExchange,
		{"GET", "/v2.1/servers?limit=2", 200, "", `{"servers":[]}`},
		{"GET", "/v2.1/flavors/detail", 200, "", `{"flavors":[{"id":"d1","name":"ds512M"},{"id":"d2","name":"ds1G"}]}`},
		{"GET", "/image/v2/images?status=active", 200, "", `{"images":[{"id":"image-1","name":"cirros-0.6.3-x86_64-disk","status":"active"}]}`},
		{"GET", "/network/v2.0/networks?name=shared", 200, "", `{"networks":[{"id":"network-1","name":"shared"}]}`},
		{"POST", "/v2.1/servers", status,
			`{"server":{"name":"web-1","flavorRef":"d1","imageRef":"image-1","networks":[{"uuid":"network-1"}]}}`, answer},
	}
}

var webServer = ServerRequest{Name: "web-1", Plan: "small", OS: "cirros"}

func TestOpenStackServerIsCreatedAndBecomesReady(t *testing.T) {
	cloud := mockOpenStack(t, append(createExchanges(202, `{"server":{"id":"server-1"}}`),
		openStackExchange{"GET", "/v2.1/servers/server-1", 200, "",
			`{"server":{"id":"server-1","name":"web-1","tenant_id":"customer-project","status":"BUILD","addresses":{}}}`},
		openStackExchange{"GET", "/v2.1/servers/server-1", 200, "",
			`{"server":{"id":"server-1","name":"web-1","tenant_id":"customer-project","status":"ACTIVE","addresses":{"shared":[{"version":6,"addr":"fd00::5"},{"version":4,"addr":"192.168.233.55"}]}}}`},
	))

	id, err := cloud.CreateServer(t.Context(), "customer-project", webServer)
	if id != "server-1" || err != nil {
		t.Fatalf("create returned id %q, error %v", id, err)
	}
	for _, want := range []Server{
		{ID: "server-1", Name: "web-1", Status: "BUILD"},
		{ID: "server-1", Name: "web-1", Status: "ACTIVE", IP: "192.168.233.55"},
	} {
		if got, err := cloud.GetServer(t.Context(), "customer-project", id); got != want || err != nil {
			t.Errorf("got %+v, error %v, want %+v", got, err, want)
		}
	}
}

func TestOpenStackCreateErrorsAreExplained(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		answer string
		want   error
	}{
		{"too little memory", 400, `{"badRequest":{"code":400,"message":"Flavor's memory is too small for requested image."}}`, errPlanTooSmall},
		{"too little disk", 400, `{"badRequest":{"code":400,"message":"Flavor's disk is too small for requested image."}}`, errPlanTooSmall},
		{"quota", 403, `{"forbidden":{"code":403,"message":"Quota exceeded for instances"}}`, errQuota},
		{"other", 400, `{"badRequest":{"code":400,"message":"Something else"}}`, errGeneral},
	} {
		t.Run(test.name, func(t *testing.T) {
			cloud := mockOpenStack(t, createExchanges(test.status, test.answer))
			if _, err := cloud.CreateServer(t.Context(), "customer-project", webServer); err != test.want {
				t.Errorf("got %v, want %v", err, test.want)
			}
		})
	}
}

func TestOpenStackGetServerErrors(t *testing.T) {
	cloud := mockOpenStack(t, []openStackExchange{
		connectExchange,
		{"GET", "/v2.1/servers/failed", 200, "",
			`{"server":{"id":"failed","tenant_id":"customer-project","status":"ERROR","fault":{"code":500,"message":"No valid host was found."}}}`},
		{"GET", "/v2.1/servers/foreign", 200, "", `{"server":{"id":"foreign","tenant_id":"other-project","status":"ACTIVE"}}`},
		{"GET", "/v2.1/servers/missing", 404, "", `{"itemNotFound":{"code":404,"message":"Instance could not be found."}}`},
	})

	server, err := cloud.GetServer(t.Context(), "customer-project", "failed")
	if err != nil || server.Status != "ERROR" || server.Error != setupError("No valid host was found.") {
		t.Errorf("failed server returned %+v, error %v", server, err)
	}
	for _, id := range []string{"foreign", "missing"} {
		if _, err := cloud.GetServer(t.Context(), "customer-project", id); err != ErrNotFound {
			t.Errorf("%s server returned error %v, want ErrNotFound", id, err)
		}
	}
}
