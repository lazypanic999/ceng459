package main

import (
	"context"
	"crypto/rand"
	"strings"
	"sync"
	"time"
)

// FakeCloud keeps servers in memory. A server stays in BUILD for a few seconds
// and then becomes ACTIVE.
//
// To see the error screens: a server whose name starts with "quota" gives a quota
// error, and one whose name starts with "fail" gives a setup error.
type FakeCloud struct {
	SetupTime time.Duration

	mu      sync.Mutex // protects the map from simultaneous requests
	servers map[string]fakeServer
}

type fakeServer struct {
	project, name string
	started       time.Time
}

func NewFakeCloud() *FakeCloud {
	return &FakeCloud{SetupTime: 6 * time.Second, servers: map[string]fakeServer{}}
}

func (c *FakeCloud) CreateServer(_ context.Context, project string, req ServerRequest) (string, error) {
	if strings.HasPrefix(req.Name, "quota") {
		return "", errQuota
	}
	c.mu.Lock()
	defer c.mu.Unlock()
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
