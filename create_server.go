package main

// Doğukan Sağlık: the "Create server" form and the page that waits until setup finishes.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// The server name is also the machine's hostname, so only these characters are allowed.
var nameRule = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]{1,29}$`)

// The id in the address is sent to OpenStack, so it must not contain characters like "/".
var idRule = regexp.MustCompile(`^[a-zA-Z0-9-]+$`)

// formData is what the create.html page shows.
type formData struct {
	Plans   []Option
	Systems []Option
	Request ServerRequest     // what the user entered, kept when there is an error
	Errors  map[string]string // field name -> error
	Error   string            // error about the whole request
}

func (s *Site) showForm(w http.ResponseWriter, r *http.Request, code int, data formData) {
	data.Plans = Plans
	data.Systems = OperatingSystems
	s.page(w, r, code, "create.html", data)
}

func (s *Site) createForm(w http.ResponseWriter, r *http.Request) {
	s.showForm(w, r, http.StatusOK, formData{
		Request: ServerRequest{Plan: "small", OS: "cirros"},
	})
}

func (s *Site) create(w http.ResponseWriter, r *http.Request) {
	req := ServerRequest{
		Name: strings.TrimSpace(r.PostFormValue("name")),
		Plan: r.PostFormValue("plan"),
		OS:   r.PostFormValue("os"),
	}
	if errs := formErrors(req); len(errs) > 0 {
		s.showForm(w, r, http.StatusBadRequest, formData{Request: req, Errors: errs})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	id, err := s.cloud.CreateServer(ctx, currentProject(r), req)
	switch {
	case errors.Is(err, errPlanTooSmall):
		s.showForm(w, r, http.StatusBadRequest, formData{Request: req, Errors: map[string]string{"plan": err.Error()}})
	case errors.Is(err, errQuota):
		s.showForm(w, r, http.StatusConflict, formData{Request: req, Error: err.Error()})
	case err != nil:
		s.showForm(w, r, http.StatusBadGateway, formData{Request: req, Error: err.Error()})
	default:
		http.Redirect(w, r, "/servers/"+id+"/setup", http.StatusSeeOther)
	}
}

func formErrors(req ServerRequest) map[string]string {
	errs := map[string]string{}
	if !nameRule.MatchString(req.Name) {
		errs["name"] = "Use 2-30 characters, starting with a letter. Only English letters, digits and hyphens are allowed."
	}
	if _, found := findOption(Plans, req.Plan); !found {
		errs["plan"] = "Choose a plan."
	}
	if _, found := findOption(OperatingSystems, req.OS); !found {
		errs["os"] = "Choose an operating system."
	}
	return errs
}

// setup is the waiting page. Its JavaScript asks for the status at the address below.
func (s *Site) setup(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, http.StatusOK, "setup.html", "/servers/"+r.PathValue("id")+"/status")
}

func (s *Site) status(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRule.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	server, err := s.cloud.GetServer(r.Context(), currentProject(r), id)
	if errors.Is(err, ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(server)
}
