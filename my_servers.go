package main

// Alperen Gül: the "My servers" page, and starting, stopping and deleting a server.

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// serversPage is what the servers.html page shows.
type serversPage struct {
	Servers []Server
	Quota   int
	Error   string // error about the last action, or about reading the list
	Failed  bool   // the list could not be read, so an empty list does not mean "no servers"
}

// Refresh reports whether the page should reload to follow a change in progress.
// A page with an error stays as it is, so the customer has time to read it.
func (p serversPage) Refresh() bool {
	if p.Error != "" {
		return false
	}
	for _, server := range p.Servers {
		if server.Busy() {
			return true
		}
	}
	return false
}

// Label is the state in words the customer understands.
// Nova keeps the old status during a change and describes the change in the task.
func (s Server) Label() string {
	switch {
	case s.Task == "deleting":
		return "Deleting"
	case s.Status == "BUILD":
		return "Setting up"
	case s.Status == "ERROR":
		return "Failed"
	case s.Task == "powering-off":
		return "Stopping"
	case s.Task == "powering-on":
		return "Starting"
	case s.Task != "":
		return "Updating"
	case s.Status == "ACTIVE":
		return "Running"
	case s.Status == "SHUTOFF":
		return "Stopped"
	}
	return s.Status
}

// Busy reports whether the state is about to change by itself.
func (s Server) Busy() bool {
	if s.Status == "ERROR" {
		return s.Task == "deleting"
	}
	return s.Status == "BUILD" || s.Task != ""
}

func (s Server) CanStart() bool { return s.Status == "SHUTOFF" && s.Task == "" }
func (s Server) CanStop() bool  { return s.Status == "ACTIVE" && s.Task == "" }

// CanDelete also allows failed and unfinished servers, because they use up the quota.
func (s Server) CanDelete() bool { return s.Task != "deleting" }

func (s *Site) myServers(w http.ResponseWriter, r *http.Request) {
	s.showServers(w, r, http.StatusOK, "")
}

// showServers sends the list, with the error of the last action above it if there is one.
func (s *Site) showServers(w http.ResponseWriter, r *http.Request, code int, message string) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	data := serversPage{Quota: customerServerQuota, Error: message}
	list, err := s.cloud.ListServers(ctx, currentProject(r))
	if err != nil {
		data.Failed = true
		if message == "" {
			code, data.Error = http.StatusBadGateway, err.Error()
		}
	}
	data.Servers = list
	s.page(w, r, code, "servers.html", data)
}

func (s *Site) startServer(w http.ResponseWriter, r *http.Request) {
	s.changeServer(w, r, s.cloud.StartServer)
}

func (s *Site) stopServer(w http.ResponseWriter, r *http.Request) {
	s.changeServer(w, r, s.cloud.StopServer)
}

func (s *Site) deleteServer(w http.ResponseWriter, r *http.Request) {
	s.changeServer(w, r, s.cloud.DeleteServer)
}

// changeServer runs one of the actions above and returns to the list.
func (s *Site) changeServer(w http.ResponseWriter, r *http.Request, change func(ctx context.Context, project, id string) error) {
	id := r.PathValue("id")
	if !idRule.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	err := change(ctx, currentProject(r), id)
	switch {
	case errors.Is(err, ErrNotFound):
		s.showServers(w, r, http.StatusNotFound, err.Error())
	case errors.Is(err, errWrongState):
		s.showServers(w, r, http.StatusConflict, err.Error())
	case err != nil:
		s.showServers(w, r, http.StatusBadGateway, err.Error())
	default:
		// The redirect keeps a page reload from sending the action again.
		http.Redirect(w, r, "/servers", http.StatusSeeOther)
	}
}
