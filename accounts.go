package main

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	customerServerQuota = 2
	errAccountExists    = UserError("That username is already taken.")
	errBadCredentials   = UserError("The username or password is incorrect.")
)

var usernameRule = regexp.MustCompile(`^[a-z][a-z0-9-]{2,29}$`)

type accountForm struct {
	Username    string
	Error       string
	JustCreated bool
}

func (s *Site) signupForm(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, http.StatusOK, "signup.html", accountForm{})
}

func (s *Site) signup(w http.ResponseWriter, r *http.Request) {
	username, password, err := credentials(w, r)
	data := accountForm{Username: username}
	switch {
	case err != nil || !usernameRule.MatchString(username):
		data.Error = "Use 3–30 characters for your username, starting with a letter. Use only letters, digits and hyphens."
	case len(password) < 12 || len(password) > 72:
		data.Error = "Use a password between 12 and 72 bytes."
	case password != r.PostForm.Get("confirm_password"):
		data.Error = "The passwords do not match."
	}
	if data.Error != "" {
		s.page(w, r, http.StatusBadRequest, "signup.html", data)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	err = s.cloud.RegisterCustomer(ctx, username, password)
	switch {
	case errors.Is(err, errAccountExists):
		data.Error = errAccountExists.Error()
		s.page(w, r, http.StatusConflict, "signup.html", data)
	case err != nil:
		data.Error = "Your account could not be created. Please try again shortly."
		s.page(w, r, http.StatusBadGateway, "signup.html", data)
	default:
		http.Redirect(w, r, "/login?created=1", http.StatusSeeOther)
	}
}

func (s *Site) loginForm(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, http.StatusOK, "login.html", accountForm{JustCreated: r.URL.Query().Get("created") == "1"})
}

func (s *Site) login(w http.ResponseWriter, r *http.Request) {
	username, password, err := credentials(w, r)
	data := accountForm{Username: username}
	if err != nil || !usernameRule.MatchString(username) || password == "" || len(password) > 72 {
		data.Error = errBadCredentials.Error()
		s.page(w, r, http.StatusUnauthorized, "login.html", data)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	project, err := s.cloud.AuthenticateCustomer(ctx, username, password)
	switch {
	case errors.Is(err, errBadCredentials):
		data.Error = errBadCredentials.Error()
		s.page(w, r, http.StatusUnauthorized, "login.html", data)
	case err != nil:
		data.Error = "You could not be signed in. Please try again shortly."
		s.page(w, r, http.StatusBadGateway, "login.html", data)
	default:
		s.startSession(w, r, username, project)
		http.Redirect(w, r, "/servers/new", http.StatusSeeOther)
	}
}

func credentials(w http.ResponseWriter, r *http.Request) (string, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		return "", "", err
	}
	username := strings.ToLower(strings.TrimSpace(r.PostForm.Get("username")))
	// Avoid echoing an oversized value back into the form.
	if len(username) > 30 {
		username = ""
	}
	return username, r.PostForm.Get("password"), nil
}

func (s *Site) logout(w http.ResponseWriter, r *http.Request) {
	s.endSession(r)
	cookie := sessionCookie(r)
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
