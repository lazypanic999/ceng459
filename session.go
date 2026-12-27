package main

import "net/http"

// currentProject returns the Keystone project name of the logged-in customer.
//
// Until login exists, DevStack's ready-made "demo" project is used.
// Person 1 will change this to return the project of the customer in the session.
func currentProject(r *http.Request) string {
	return "demo"
}
