package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/config"
	"github.com/gophercloud/gophercloud/v2/openstack/config/clouds"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/limits"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/registeredlimits"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/services"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
)

const customerDomainID = "default"

func (c *OpenStackCloud) RegisterCustomer(ctx context.Context, username, password string) error {
	err := c.registerCustomer(ctx, username, password)
	if err != nil && err != errAccountExists {
		log.Printf("could not register customer %q: %v", username, err)
	}
	return err
}

func (c *OpenStackCloud) registerCustomer(ctx context.Context, username, password string) (err error) {
	options := []clouds.ParseOption{clouds.WithCloudName(c.cloud)}
	if c.unifiedQuotas {
		options = append(options, clouds.WithScope(&gophercloud.AuthScope{System: true}))
	}
	auth, region, tls, err := clouds.Parse(options...)
	if err != nil {
		return err
	}
	client, err := config.NewProviderClient(ctx, auth, config.WithTLSConfig(tls))
	if err != nil {
		return err
	}
	identity, err := openstack.NewIdentityV3(client, gophercloud.EndpointOpts{})
	if err != nil {
		return err
	}
	token, ok := client.GetAuthResult().(tokens.CreateResult)
	if !ok {
		return fmt.Errorf("expected a Keystone v3 response")
	}
	admin, err := token.ExtractUser()
	if err != nil {
		return err
	}
	if admin == nil || admin.ID == "" {
		return fmt.Errorf("Keystone did not return the configured admin user")
	}
	adminRole, err := roleID(ctx, identity, "admin")
	if err != nil {
		return err
	}
	memberRole, err := roleID(ctx, identity, "member")
	if err != nil {
		return err
	}
	setQuota, err := c.customerQuotaSetter(ctx, identity, client, region)
	if err != nil {
		return err
	}

	name := "customer-" + username
	project, err := projects.Create(ctx, identity, projects.CreateOpts{
		Name:     name,
		DomainID: customerDomainID,
	}).Extract()
	if gophercloud.ResponseCodeIs(err, http.StatusConflict) {
		return errAccountExists
	}
	if err != nil {
		return fmt.Errorf("create project: %w", err)
	}

	// Roll back only resources created by this request, even if the browser disconnects.
	var userID string
	var undoQuota func(context.Context) error
	defer func() {
		if err == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if userID != "" {
			logCleanup("user "+userID, users.Delete(cleanup, identity, userID).ExtractErr())
		}
		if undoQuota != nil {
			logCleanup("quota for "+project.ID, undoQuota(cleanup))
		}
		logCleanup("project "+project.ID, projects.Delete(cleanup, identity, project.ID).ExtractErr())
	}()

	if err = roles.Assign(ctx, identity, adminRole, roles.AssignOpts{UserID: admin.ID, ProjectID: project.ID}).ExtractErr(); err != nil {
		return fmt.Errorf("assign service admin: %w", err)
	}
	undoQuota, err = setQuota(ctx, project.ID)
	if err != nil {
		return fmt.Errorf("set server quota: %w", err)
	}

	enabled := false
	user, err := users.Create(ctx, identity, users.CreateOpts{
		Name:             name,
		DomainID:         customerDomainID,
		DefaultProjectID: project.ID,
		Password:         password,
		Enabled:          &enabled,
	}).Extract()
	if gophercloud.ResponseCodeIs(err, http.StatusConflict) {
		return errAccountExists
	}
	if err != nil {
		return credentialRequestError("create Keystone user", err)
	}
	userID = user.ID
	if err = roles.Assign(ctx, identity, memberRole, roles.AssignOpts{UserID: userID, ProjectID: project.ID}).ExtractErr(); err != nil {
		return fmt.Errorf("assign customer role: %w", err)
	}
	enabled = true
	if err = users.Update(ctx, identity, userID, users.UpdateOpts{Enabled: &enabled}).Err; err != nil {
		return fmt.Errorf("enable customer: %w", err)
	}
	return nil
}

func (c *OpenStackCloud) AuthenticateCustomer(ctx context.Context, username, password string) (string, error) {
	admin, _, tls, err := clouds.Parse(clouds.WithCloudName(c.cloud))
	if err != nil {
		log.Printf("could not load Keystone configuration: %v", err)
		return "", err
	}
	name := "customer-" + username
	client, err := config.NewProviderClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint: admin.IdentityEndpoint,
		Username:         name,
		Password:         password,
		DomainID:         customerDomainID,
		Scope:            &gophercloud.AuthScope{ProjectName: name, DomainID: customerDomainID},
	}, config.WithTLSConfig(tls))
	if gophercloud.ResponseCodeIs(err, http.StatusUnauthorized) ||
		gophercloud.ResponseCodeIs(err, http.StatusForbidden) ||
		gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
		return "", errBadCredentials
	}
	if err != nil {
		err = credentialRequestError("authenticate with Keystone", err)
		log.Print(err)
		return "", err
	}
	token, ok := client.GetAuthResult().(tokens.CreateResult)
	if !ok {
		return "", fmt.Errorf("expected a Keystone v3 response")
	}
	project, err := token.ExtractProject()
	if err != nil {
		return "", err
	}
	if project == nil || project.ID == "" || project.Name != name || project.Domain.ID != customerDomainID {
		return "", errBadCredentials
	}
	return project.ID, nil
}

// Keystone may include request data in errors. Avoid logging password-bearing responses.
func credentialRequestError(action string, err error) error {
	if response, ok := errors.AsType[gophercloud.ErrUnexpectedResponseCode](err); ok {
		return fmt.Errorf("%s failed (HTTP %d)", action, response.Actual)
	}
	return fmt.Errorf("%s failed (%T)", action, err)
}

func roleID(ctx context.Context, identity *gophercloud.ServiceClient, name string) (string, error) {
	pages, err := roles.List(identity, roles.ListOpts{Name: name}).AllPages(ctx)
	if err != nil {
		return "", err
	}
	list, err := roles.ExtractRoles(pages)
	if err != nil {
		return "", err
	}
	if len(list) != 1 || list[0].Name != name {
		return "", fmt.Errorf("expected one Keystone role named %q", name)
	}
	return list[0].ID, nil
}

func logCleanup(resource string, err error) {
	if err != nil && !gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
		log.Printf("could not roll back %s: %v", resource, err)
	}
}

type quotaSetter func(context.Context, string) (func(context.Context) error, error)

func (c *OpenStackCloud) customerQuotaSetter(ctx context.Context, identity *gophercloud.ServiceClient, client *gophercloud.ProviderClient, region gophercloud.EndpointOpts) (quotaSetter, error) {
	if !c.unifiedQuotas {
		nova, err := openstack.NewComputeV2(client, region)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, projectID string) (func(context.Context) error, error) {
			undo := func(ctx context.Context) error {
				return quotasets.Delete(ctx, nova, projectID).Err
			}
			maxServers := customerServerQuota
			return undo, quotasets.Update(ctx, nova, projectID, quotasets.UpdateOpts{Instances: &maxServers}).Err
		}, nil
	}

	pages, err := services.List(identity, services.ListOpts{ServiceType: "compute", Name: "nova"}).AllPages(ctx)
	if err != nil {
		return nil, err
	}
	compute, err := services.ExtractServices(pages)
	if err != nil {
		return nil, err
	}
	if len(compute) != 1 {
		return nil, fmt.Errorf("expected one Keystone compute service named nova")
	}
	pages, err = registeredlimits.List(identity, registeredlimits.ListOpts{
		ServiceID: compute[0].ID, ResourceName: "servers",
	}).AllPages(ctx)
	if err != nil {
		return nil, err
	}
	registered, err := registeredlimits.ExtractRegisteredLimits(pages)
	if err != nil {
		return nil, err
	}

	// Prefer the configured region's registered limit, then try the global limit.
	var selected *registeredlimits.RegisteredLimit
	for i, limit := range registered {
		if limit.RegionID == region.Region {
			selected = &registered[i]
			break
		}
		if limit.RegionID == "" {
			selected = &registered[i]
		}
	}
	if selected == nil {
		return nil, fmt.Errorf("no Nova registered limit for servers in region %q", region.Region)
	}
	return func(ctx context.Context, projectID string) (func(context.Context) error, error) {
		created, err := limits.BatchCreate(ctx, identity, limits.BatchCreateOpts{{
			ProjectID: projectID, ServiceID: selected.ServiceID, RegionID: selected.RegionID,
			ResourceName: selected.ResourceName, ResourceLimit: customerServerQuota,
		}}).Extract()
		if err != nil {
			return nil, err
		}
		if len(created) != 1 || created[0].ID == "" {
			return nil, fmt.Errorf("Keystone did not return the new server limit")
		}
		return func(ctx context.Context) error {
			return limits.Delete(ctx, identity, created[0].ID).ExtractErr()
		}, nil
	}, nil
}
