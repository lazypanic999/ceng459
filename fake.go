package main

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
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
}

type fakeServer struct {
	project, name string
	started       time.Time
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
	c.servers[id] = fakeServer{project: project, name: req.Name, started: time.Now()}
	return id, nil
}

func (c *FakeCloud) GetServer(_ context.Context, project, id string) (Server, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, found := c.servers[id]
	if !found || s.project != project {
		return Server{}, ErrNotFound
	}

	result := Server{ID: id, Name: s.name, Status: "BUILD"}
	if time.Since(s.started) < c.SetupTime {
		return result, nil
	}
	if strings.HasPrefix(s.name, "fail") {
		result.Status = "ERROR"
		result.Error = setupError("No valid host was found")
	} else {
		result.Status = "ACTIVE"
		result.IP = "192.168.233.10"
	}
	return result, nil
}
