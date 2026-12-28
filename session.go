package main

import (
	"context"
	"crypto/rand"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName = "ceng459_session"
	sessionLifetime   = 12 * time.Hour
)

type session struct {
	username string
	project  string
	expires  time.Time
}

type sessionStore struct {
	mu     sync.Mutex
	active map[string]session
}

type sessionKey struct{}

// currentProject returns the authenticated customer's project ID.
func currentProject(r *http.Request) string {
	account, _ := r.Context().Value(sessionKey{}).(session)
	return account.project
}

func sessionCookie(r *http.Request) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookieName,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	}
}

func (s *Site) startSession(w http.ResponseWriter, r *http.Request, username, project string) {
	s.endSession(r)
	now := time.Now()
	cookie := sessionCookie(r)
	cookie.Value = rand.Text()
	cookie.MaxAge = int(sessionLifetime / time.Second)

	s.sessions.mu.Lock()
	if s.sessions.active == nil {
		s.sessions.active = make(map[string]session)
	}
	for token, account := range s.sessions.active {
		if !now.Before(account.expires) {
			delete(s.sessions.active, token)
		}
	}
	s.sessions.active[cookie.Value] = session{username: username, project: project, expires: now.Add(sessionLifetime)}
	s.sessions.mu.Unlock()
	http.SetCookie(w, cookie)
}

func (s *Site) endSession(r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		s.sessions.mu.Lock()
		delete(s.sessions.active, cookie.Value)
		s.sessions.mu.Unlock()
	}
}

func (s *Site) sessionFor(r *http.Request) session {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return session{}
	}
	s.sessions.mu.Lock()
	defer s.sessions.mu.Unlock()
	account, found := s.sessions.active[cookie.Value]
	if found && !time.Now().Before(account.expires) {
		delete(s.sessions.active, cookie.Value)
		return session{}
	}
	return account
}

func (s *Site) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		account := s.sessionFor(r)
		if account.project == "" {
			if strings.HasSuffix(r.URL.Path, "/status") {
				http.Error(w, "Sign in to check server status.", http.StatusUnauthorized)
			} else {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			}
			return
		}
		ctx := context.WithValue(r.Context(), sessionKey{}, account)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
