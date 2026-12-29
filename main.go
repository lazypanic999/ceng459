// CENG 459 term project: a small cloud provider on top of OpenStack.
// Run with: go run .
package main

import (
	"embed"
	"html/template"
	"log"
	"net/http"
	"os"
)

// The pages are embedded in the program, so there are no extra files to deploy.
//
//go:embed templates static
var files embed.FS

// Site holds what all pages share.
type Site struct {
	cloud    Cloud
	sessions sessionStore
}

// Routes defines the addresses of the site. Everyone adds their own pages here.
func (s *Site) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.FileServerFS(files))
	mux.Handle("GET /{$}", http.RedirectHandler("/servers", http.StatusFound))

	mux.HandleFunc("GET /signup", s.signupForm)
	mux.HandleFunc("POST /signup", s.signup)
	mux.HandleFunc("GET /login", s.loginForm)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.logout)

	servers := http.NewServeMux()
	mux.Handle("/servers", s.requireLogin(servers))
	mux.Handle("/servers/", s.requireLogin(servers))

	// Person 2: server creation
	servers.HandleFunc("GET /servers/new", s.createForm)
	servers.HandleFunc("POST /servers/new", s.create)
	servers.HandleFunc("GET /servers/{id}/setup", s.setup)
	servers.HandleFunc("GET /servers/{id}/status", s.status)

	// Alperen Gül: "My servers" page, start, stop, delete
	servers.HandleFunc("GET /servers", s.myServers)
	servers.HandleFunc("POST /servers/{id}/start", s.startServer)
	servers.HandleFunc("POST /servers/{id}/stop", s.stopServer)
	servers.HandleFunc("POST /servers/{id}/delete", s.deleteServer)

	// Stops other sites from submitting forms on the user's behalf (CSRF).
	return http.NewCrossOriginProtection().Handler(mux)
}

// page places the given page inside templates/base.html and sends it.
func (s *Site) page(w http.ResponseWriter, r *http.Request, code int, name string, data any) {
	t, err := template.ParseFS(files, "templates/base.html", "templates/"+name)
	if err != nil {
		log.Printf("could not read page: %v", err)
		http.Error(w, "The page could not be displayed.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_, fake := s.cloud.(*FakeCloud)
	account, _ := r.Context().Value(sessionKey{}).(session)
	err = t.Execute(w, map[string]any{"DemoMode": fake, "Data": data, "Username": account.username})
	if err != nil {
		log.Printf("could not send page: %v", err)
	}
}

// setting reads an environment variable, or returns the default if it is not set.
func setting(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func main() {
	cloud, err := SelectCloud(setting("CLOUD", "fake"))
	if err != nil {
		log.Fatal(err)
	}
	site := &Site{cloud: cloud}
	log.Println("Site is running: http://localhost:8080")
	log.Fatal(http.ListenAndServe("localhost:8080", site.Routes()))
}
