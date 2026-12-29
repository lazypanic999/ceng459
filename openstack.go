package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/config"
	"github.com/gophercloud/gophercloud/v2/openstack/config/clouds"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/pagination"
)

// OpenStackCloud connects with the admin account in clouds.yaml and does the
// work inside the customer's project.
type OpenStackCloud struct {
	cloud   string // name in clouds.yaml
	network string // network the servers are attached to

	unifiedQuotas bool

	mu          sync.Mutex
	connections map[string]*connection // project ID -> connection
}

// connection is an OpenStack session opened for one project.
type connection struct {
	createMu  sync.Mutex // keeps the quota check and submission together
	projectID string
	nova      *gophercloud.ServiceClient // servers
	glance    *gophercloud.ServiceClient // images
	neutron   *gophercloud.ServiceClient // networks
}

func NewOpenStackCloud(cloud, network string) *OpenStackCloud {
	return &OpenStackCloud{cloud: cloud, network: network, connections: map[string]*connection{}}
}

// connect opens a connection to the project, or reuses the one that is already open.
func (c *OpenStackCloud) connect(ctx context.Context, project string) (*connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if conn, found := c.connections[project]; found {
		return conn, nil
	}

	auth, region, tls, err := clouds.Parse(clouds.WithCloudName(c.cloud), clouds.WithProjectID(project),
		clouds.WithScope(&gophercloud.AuthScope{ProjectID: project}))
	if err != nil {
		return nil, err
	}
	auth.AllowReauth = true // log in again when the token expires
	client, err := config.NewProviderClient(ctx, auth, config.WithTLSConfig(tls))
	if err != nil {
		return nil, err
	}

	token, ok := client.GetAuthResult().(tokens.CreateResult)
	if !ok {
		return nil, errors.New("expected a Keystone v3 response")
	}
	p, err := token.ExtractProject()
	if err != nil {
		return nil, err
	}
	if p == nil || p.ID != project {
		return nil, errors.New("OpenStack returned a session outside the requested project")
	}

	conn := &connection{projectID: p.ID}
	if conn.nova, err = openstack.NewComputeV2(client, region); err != nil {
		return nil, err
	}
	if conn.glance, err = openstack.NewImageV2(client, region); err != nil {
		return nil, err
	}
	if conn.neutron, err = openstack.NewNetworkV2(client, region); err != nil {
		return nil, err
	}
	c.connections[project] = conn
	return conn, nil
}

func (c *OpenStackCloud) CreateServer(ctx context.Context, project string, req ServerRequest) (string, error) {
	id, err := c.createServer(ctx, project, req)
	if err != nil {
		log.Printf("could not create server: %v", err)
		return "", toUserError(err)
	}
	return id, nil
}

func (c *OpenStackCloud) createServer(ctx context.Context, project string, req ServerRequest) (string, error) {
	plan, _ := findOption(Plans, req.Plan)
	system, _ := findOption(OperatingSystems, req.OS)

	conn, err := c.connect(ctx, project)
	if err != nil {
		return "", err
	}
	conn.createMu.Lock()
	defer conn.createMu.Unlock()

	// Count pending servers too. Nova can reject an over-quota build after accepting the request.
	if err := checkServerQuota(ctx, conn.nova); err != nil {
		return "", err
	}
	flavorID, err := findFlavor(ctx, conn.nova, plan)
	if err != nil {
		return "", err
	}
	imageID, err := findImage(ctx, conn.glance, system)
	if err != nil {
		return "", err
	}
	networkID, err := findNetwork(ctx, conn.neutron, c.network)
	if err != nil {
		return "", err
	}

	server, err := servers.Create(ctx, conn.nova, servers.CreateOpts{
		Name:      req.Name,
		FlavorRef: flavorID,
		ImageRef:  imageID,
		Networks:  []servers.Network{{UUID: networkID}},
	}, nil).Extract()
	if err != nil {
		return "", err
	}
	return server.ID, nil
}

func checkServerQuota(ctx context.Context, nova *gophercloud.ServiceClient) error {
	count := 0
	return servers.ListSimple(nova, servers.ListOpts{Limit: customerServerQuota}).EachPage(ctx, func(_ context.Context, page pagination.Page) (bool, error) {
		listed, err := servers.ExtractServers(page)
		if err != nil {
			return false, err
		}
		count += len(listed)
		if count >= customerServerQuota {
			return false, errQuota
		}
		return true, nil
	})
}

func (c *OpenStackCloud) GetServer(ctx context.Context, project, id string) (Server, error) {
	conn, err := c.connect(ctx, project)
	if err != nil {
		log.Printf("could not connect to OpenStack: %v", err)
		return Server{}, toUserError(err)
	}
	s, err := servers.Get(ctx, conn.nova, id).Extract()
	if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
		return Server{}, ErrNotFound
	}
	if err != nil {
		log.Printf("could not read server status: %v", err)
		return Server{}, toUserError(err)
	}
	// The admin account can see everyone's servers, so we check the project ourselves.
	if s.TenantID != conn.projectID {
		return Server{}, ErrNotFound
	}

	if s.Status == "ERROR" {
		log.Printf("server %s could not be set up: %s", s.ID, s.Fault.Message)
	}
	return describeServer(s), nil
}

// describeServer picks what the site shows from Nova's answer.
func describeServer(s *servers.Server) Server {
	result := Server{ID: s.ID, Name: s.Name, Status: s.Status, Task: s.TaskState, IP: findIPv4(s)}
	if s.Status == "ERROR" {
		result.Error = setupError(s.Fault.Message)
	}
	return result
}

func (c *OpenStackCloud) ListServers(ctx context.Context, project string) ([]Server, error) {
	list, err := c.listServers(ctx, project)
	if err != nil {
		log.Printf("could not list servers: %v", err)
		return nil, toUserError(err)
	}
	return list, nil
}

func (c *OpenStackCloud) listServers(ctx context.Context, project string) ([]Server, error) {
	conn, err := c.connect(ctx, project)
	if err != nil {
		return nil, err
	}
	// Without the all_tenants option, Nova only lists the project we are connected to.
	pages, err := servers.List(conn.nova, nil).AllPages(ctx)
	if err != nil {
		return nil, err
	}
	found, err := servers.ExtractServers(pages)
	if err != nil {
		return nil, err
	}
	var list []Server
	for i := range found {
		// The connection has admin rights, so check the owner here as well.
		if found[i].TenantID == conn.projectID {
			list = append(list, describeServer(&found[i]))
		}
	}
	return list, nil
}

func (c *OpenStackCloud) StartServer(ctx context.Context, project, id string) error {
	return c.changeServer(ctx, project, id, "start", func(nova *gophercloud.ServiceClient) error {
		return servers.Start(ctx, nova, id).ExtractErr()
	})
}

func (c *OpenStackCloud) StopServer(ctx context.Context, project, id string) error {
	return c.changeServer(ctx, project, id, "stop", func(nova *gophercloud.ServiceClient) error {
		return servers.Stop(ctx, nova, id).ExtractErr()
	})
}

func (c *OpenStackCloud) DeleteServer(ctx context.Context, project, id string) error {
	return c.changeServer(ctx, project, id, "delete", func(nova *gophercloud.ServiceClient) error {
		return servers.Delete(ctx, nova, id).ExtractErr()
	})
}

// changeServer runs the action only if the server belongs to the project. The admin
// account could change anyone's server, so GetServer checks the owner first.
func (c *OpenStackCloud) changeServer(ctx context.Context, project, id, action string, change func(*gophercloud.ServiceClient) error) error {
	if _, err := c.GetServer(ctx, project, id); err != nil {
		return err
	}
	conn, err := c.connect(ctx, project)
	if err == nil {
		err = change(conn.nova)
	}
	switch {
	case err == nil:
		return nil
	case gophercloud.ResponseCodeIs(err, http.StatusNotFound):
		return ErrNotFound // deleted after the check
	case gophercloud.ResponseCodeIs(err, http.StatusConflict):
		return errWrongState // for example, stopping a server that is already stopped
	}
	log.Printf("could not %s server %s: %v", action, id, err)
	return toUserError(err)
}

func findFlavor(ctx context.Context, nova *gophercloud.ServiceClient, plan Option) (string, error) {
	pages, err := flavors.ListDetail(nova, nil).AllPages(ctx)
	if err != nil {
		return "", err
	}
	list, err := flavors.ExtractFlavors(pages)
	if err != nil {
		return "", err
	}
	for _, f := range list {
		if f.Name == plan.OpenStack {
			return f.ID, nil
		}
	}
	return "", UserError(fmt.Sprintf("OpenStack has no plan named '%s'.", plan.OpenStack))
}

func findImage(ctx context.Context, glance *gophercloud.ServiceClient, system Option) (string, error) {
	pages, err := images.List(glance, images.ListOpts{Status: images.ImageStatusActive}).AllPages(ctx)
	if err != nil {
		return "", err
	}
	list, err := images.ExtractImages(pages)
	if err != nil {
		return "", err
	}
	for _, i := range list {
		if strings.HasPrefix(i.Name, system.OpenStack) {
			return i.ID, nil
		}
	}
	return "", UserError(fmt.Sprintf("The %s image has not been uploaded to OpenStack.", system.Name))
}

func findNetwork(ctx context.Context, neutron *gophercloud.ServiceClient, name string) (string, error) {
	pages, err := networks.List(neutron, networks.ListOpts{Name: name}).AllPages(ctx)
	if err != nil {
		return "", err
	}
	list, err := networks.ExtractNetworks(pages)
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", UserError(fmt.Sprintf("OpenStack has no network named '%s'.", name))
	}
	return list[0].ID, nil
}

// findIPv4 returns the server's first IPv4 address. It can be empty until setup finishes.
func findIPv4(s *servers.Server) string {
	for _, network := range s.Addresses {
		addresses, _ := network.([]any)
		for _, a := range addresses {
			address, _ := a.(map[string]any)
			if address["version"] == float64(4) {
				ip, _ := address["addr"].(string)
				return ip
			}
		}
	}
	return ""
}

// toUserError turns a technical error into the message shown to the user.
func toUserError(err error) error {
	if u, ok := errors.AsType[UserError](err); ok {
		return u
	}
	if (gophercloud.ResponseCodeIs(err, http.StatusForbidden) ||
		gophercloud.ResponseCodeIs(err, http.StatusRequestEntityTooLarge)) &&
		strings.Contains(strings.ToLower(err.Error()), "quota") {
		return errQuota
	}
	// Nova compares the flavor with the image's minimum memory and disk before it accepts the server.
	if gophercloud.ResponseCodeIs(err, http.StatusBadRequest) &&
		(strings.Contains(err.Error(), "Flavor's memory is too small") ||
			strings.Contains(err.Error(), "Flavor's disk is")) {
		return errPlanTooSmall
	}
	return errGeneral
}
