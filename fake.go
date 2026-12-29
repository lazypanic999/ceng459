package main

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// FakeCloud keeps servers in memory. A server stays in BUILD for a few seconds
// and then becomes ACTIVE.
//
// To see the error screens: a server whose name starts with "quota" gives a quota
// error, and one whose name starts with "fail" gives a setup error. A name that
// starts with "big" is too large for the Small plan.
type FakeCloud struct {
	SetupTime time.Duration

	mu      sync.Mutex // protects the map from simultaneous requests
	servers map[string]fakeServer
	users   map[string]fakeCustomer
	created int // gives each server its own IP address
}

type fakeServer struct {
	project, name string
	started       time.Time
	ip            string
	stopped       bool
}

type fakeCustomer struct {
	project string
	salt    [16]byte
	hash    []byte
}

func NewFakeCloud() *FakeCloud {
	return &FakeCloud{
		SetupTime: 6 * time.Second,
		servers:   make(map[string]fakeServer),
		users:     make(map[string]fakeCustomer),
	}
}

func (c *FakeCloud) RegisterCustomer(_ context.Context, username, password string) error {
	user := fakeCustomer{project: rand.Text()}
	rand.Read(user.salt[:])
	hash, err := pbkdf2.Key(sha256.New, password, user.salt[:], 600_000, 32)
	if err != nil {
		return err
	}
	user.hash = hash

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.users[username]; exists {
		return errAccountExists
	}
	c.users[username] = user
	return nil
}

func (c *FakeCloud) AuthenticateCustomer(_ context.Context, username, password string) (string, error) {
	c.mu.Lock()
	user, found := c.users[username]
	c.mu.Unlock()

	hash, err := pbkdf2.Key(sha256.New, password, user.salt[:], 600_000, 32)
	if err != nil {
		return "", err
	}
	if subtle.ConstantTimeCompare(hash, user.hash) != 1 || !found {
		return "", errBadCredentials
	}
	return user.project, nil
}

func (c *FakeCloud) CreateServer(_ context.Context, project string, req ServerRequest) (string, error) {
	if strings.HasPrefix(req.Name, "quota") {
		return "", errQuota
	}
	if strings.HasPrefix(req.Name, "big") && req.Plan == "small" {
		return "", errPlanTooSmall
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	count := 0
	for _, server := range c.servers {
		if server.project == project {
			count++
		}
	}
	if count >= customerServerQuota {
		return "", errQuota
	}
	id := rand.Text()
	c.servers[id] = fakeServer{
		project: project,
		name:    req.Name,
		started: time.Now(),
		ip:      fmt.Sprintf("192.168.233.%d", 10+c.created%200),
	}
	c.created++
	return id, nil
}

func (c *FakeCloud) GetServer(_ context.Context, project, id string) (Server, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, found := c.servers[id]
	if !found || s.project != project {
		return Server{}, ErrNotFound
	}
	return c.describe(id, s), nil
}

// describe works out the state of a server from the time that has passed.
func (c *FakeCloud) describe(id string, s fakeServer) Server {
	result := Server{ID: id, Name: s.name, Status: "BUILD"}
	if time.Since(s.started) < c.SetupTime {
		return result
	}
	if strings.HasPrefix(s.name, "fail") {
		result.Status = "ERROR"
		result.Error = setupError("No valid host was found")
		return result
	}
	result.IP = s.ip
	result.Status = "ACTIVE"
	if s.stopped {
		result.Status = "SHUTOFF"
	}
	return result
}

func (c *FakeCloud) ListServers(_ context.Context, project string) ([]Server, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var ids []string
	for id, s := range c.servers {
		if s.project == project {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b string) int {
		return c.servers[b].started.Compare(c.servers[a].started)
	})
	var list []Server
	for _, id := range ids {
		list = append(list, c.describe(id, c.servers[id]))
	}
	return list, nil
}

func (c *FakeCloud) StartServer(_ context.Context, project, id string) error {
	return c.setStopped(project, id, "SHUTOFF", false)
}

func (c *FakeCloud) StopServer(_ context.Context, project, id string) error {
	return c.setStopped(project, id, "ACTIVE", true)
}

// setStopped starts or stops a server that is in the required status, like Nova does.
func (c *FakeCloud) setStopped(project, id, required string, stopped bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, found := c.servers[id]
	if !found || s.project != project {
		return ErrNotFound
	}
	if c.describe(id, s).Status != required {
		return errWrongState
	}
	s.stopped = stopped
	c.servers[id] = s
	return nil
}

func (c *FakeCloud) DeleteServer(_ context.Context, project, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, found := c.servers[id]; !found || s.project != project {
		return ErrNotFound
	}
	delete(c.servers, id)
	return nil
}
