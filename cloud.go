package main

import (
	"context"
	"fmt"
	"strings"
)

// Cloud is what the site needs from OpenStack. It has two versions:
//
//	FakeCloud       for trying the site without DevStack (fake.go)
//	OpenStackCloud  the real OpenStack (openstack.go)
//
// The site does not know which one it uses. The CLOUD environment variable selects it.
type Cloud interface {
	// RegisterCustomer creates an account with a dedicated project and a server quota.
	RegisterCustomer(ctx context.Context, username, password string) error
	// AuthenticateCustomer verifies the credentials and returns the customer's project ID.
	AuthenticateCustomer(ctx context.Context, username, password string) (string, error)

	// CreateServer starts the setup and returns the server id without waiting for it to finish.
	CreateServer(ctx context.Context, project string, req ServerRequest) (string, error)
	// GetServer returns the current state of the server.
	// It returns ErrNotFound if the server does not exist or belongs to another project.
	GetServer(ctx context.Context, project, id string) (Server, error)

	// ListServers returns all servers of the project, newest first, including failed ones.
	ListServers(ctx context.Context, project string) ([]Server, error)
	// StartServer, StopServer and DeleteServer return when OpenStack accepts the request.
	// They return ErrNotFound for another project's server, and errWrongState if the
	// server's current state does not allow the action.
	StartServer(ctx context.Context, project, id string) error
	StopServer(ctx context.Context, project, id string) error
	DeleteServer(ctx context.Context, project, id string) error
}

// ServerRequest is the information that comes from the form.
type ServerRequest struct {
	Name string
	Plan string
	OS   string
}

// Server is the server information shown on the page.
type Server struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"` // OpenStack status: BUILD, ACTIVE, SHUTOFF, ERROR...
	Task   string `json:"task"`   // change in progress, such as powering-off; usually empty
	IP     string `json:"ip"`
	Error  string `json:"error"`
}

// Option is a plan or an operating system in the form.
type Option struct {
	Code        string // value sent by the form
	Name        string // name shown on the page
	Description string
	OpenStack   string // flavor name, or the beginning of the image name, in OpenStack
}

// Plans match the flavors that come with DevStack.
var Plans = []Option{
	{Code: "small", Name: "Small", Description: "1 vCPU, 512 MB RAM, 5 GB disk", OpenStack: "ds512M"},
	{Code: "medium", Name: "Medium", Description: "1 vCPU, 1 GB RAM, 10 GB disk", OpenStack: "ds1G"},
}

// OperatingSystems are found by the beginning of the image name, so a new version still matches.
var OperatingSystems = []Option{
	{Code: "cirros", Name: "CirrOS (small test system)", OpenStack: "cirros"},
	{Code: "ubuntu", Name: "Ubuntu 24.04", OpenStack: "noble-server-cloudimg"},
}

func findOption(list []Option, code string) (Option, bool) {
	for _, o := range list {
		if o.Code == code {
			return o, true
		}
	}
	return Option{}, false
}

// UserError is an error whose message can be shown directly to the user.
type UserError string

func (e UserError) Error() string { return string(e) }

const (
	ErrNotFound = UserError("Server not found.")
	errGeneral  = UserError("OpenStack could not be reached or rejected the request. Please try again shortly.")
	errQuota    = UserError("You have reached your server quota. Delete a server to create a new one.")

	errWrongState   = UserError("The server cannot do this in its current state. Wait a moment and try again.")
	errPlanTooSmall = UserError("This plan is too small for the operating system. Choose a larger plan.")
)

// setupError turns Nova's technical error into a message the user understands.
func setupError(message string) string {
	message = strings.ToLower(message)
	if strings.Contains(message, "quota exceeded") {
		return errQuota.Error()
	}
	if strings.Contains(message, "no valid host") {
		return "The cloud does not have enough room for this plan. Try a smaller plan."
	}
	return "The server could not be set up. Try again, and contact the administrator if it keeps failing."
}

// SelectCloud returns the fake or the real connection, based on the CLOUD setting.
func SelectCloud(kind string) (Cloud, error) {
	switch kind {
	case "fake":
		return NewFakeCloud(), nil
	case "openstack":
		c := NewOpenStackCloud(setting("OS_CLOUD", "devstack-admin"), setting("NETWORK", "shared"))
		switch mode := setting("NOVA_QUOTA_MODE", "legacy"); mode {
		case "legacy":
		case "unified":
			c.unifiedQuotas = true
		default:
			return nil, fmt.Errorf("NOVA_QUOTA_MODE must be 'unified' or 'legacy', got %q", mode)
		}
		return c, nil
	}
	return nil, fmt.Errorf("CLOUD must be 'fake' or 'openstack', not %q", kind)
}
