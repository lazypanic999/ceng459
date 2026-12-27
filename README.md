# CENG 459 Term Project: Cloud Service Provider on OpenStack

A top-level user management service on top of OpenStack. A customer signs up on the website, chooses a server in a form, and the system sets it up in OpenStack automatically, in a similar way to commercial cloud providers.

**Assignment** (additional points, topic 2, 3 students):

> Develop a Top Level User Management Service on top of Openstack services to be utilized as a Cloud Service Provider.
> Automate the User Defined Infrastructure Specifications to be realized by the Openstack in a similar manner as commercial systems.

**Status:** The work is being divided and development has not started. The repository contains a first draft of Person 2's part. It works with a fake cloud and has not been tested on a real DevStack yet.

## Work division

Everyone writes both the pages and the backend of their own feature.

| | Person 1: Accounts | Person 2: Infrastructure creation | Person 3: Infrastructure management |
|---|---|---|---|
| **Who** | To be decided | [@lazypanic999](https://github.com/lazypanic999) | To be decided |
| **Tasks** | Sign-up and login pages<br>Automatic Keystone project and user for each new customer<br>Customer quota (for example, at most 2 servers) | "Create server" form: name, plan (Small/Medium), operating system<br>Automatic server creation in OpenStack from the form, on DevStack's ready-made network<br>Waiting until setup finishes, and error messages | "My servers" page: list, status, IP address<br>Start, stop and delete<br>Customers see only their own servers |
| **Done when** | A new customer's project is visible in Horizon | Submitting the form sets up the server by itself | A server can be stopped and deleted from the website |

**Together:** DevStack installation, database tables, integration and testing, report and presentation (everyone writes their own section).

## Running the site

Requires Go 1.26 or later (https://go.dev/dl).

```
go run .
```

Then open http://localhost:8080. Tests: `go test`

In demo mode, name a server `quota-1` (quota reached) or `fail-1` (setup error) to see the error screens.

## How server creation works

1. The form is submitted and `create_server.go` checks the input.
2. `openstack.go` finds the plan, image and network in OpenStack and asks Nova to create the server. Nova returns an id immediately and continues the setup in the background (`BUILD`).
3. The browser opens the waiting page and asks for the status every 2 seconds. `ACTIVE` shows the IP address, `ERROR` shows the problem.

This part uses no database, because OpenStack already holds the real state of the servers.

| File | Purpose | Changed by |
|---|---|---|
| `main.go` | Starts the site, defines the addresses | Everyone |
| `session.go` | Project of the logged-in customer | Person 1 |
| `create_server.go` | Form, input checks, waiting page | Person 2 |
| `cloud.go` | What the site needs from OpenStack, plans, errors | Persons 2 and 3 |
| `openstack.go` | Real OpenStack connection ([Gophercloud](https://github.com/gophercloud/gophercloud)) | Persons 2 and 3 |
| `fake.go` | Fake cloud for working without DevStack | Persons 2 and 3 |
| `templates/`, `static/` | Pages | Everyone |

## Adding a page

Everyone creates their own `.go` file (such as `accounts.go` or `my_servers.go`) that starts with `package main`.

1. Write the page:

   ```go
   func (s *Site) signupForm(w http.ResponseWriter, r *http.Request) {
       s.page(w, http.StatusOK, "signup.html", nil)
   }
   ```

2. Create `templates/signup.html`. The shared layout comes from `base.html`:

   ```html
   {{define "title"}}Sign up{{end}}
   {{define "content"}}<h1>Sign up</h1>{{end}}
   ```

3. Add its address to the `Routes` function in `main.go`:

   ```go
   mux.HandleFunc("GET /signup", s.signupForm)
   ```

## Notes for Person 1

- At login, store the customer's Keystone project name in the session. Then make `currentProject` in `session.go` return that name instead of `"demo"`. Servers are then created in that project, and nothing else has to change.
- Require login for the pages that start with `/servers/`.
- Give the `admin` user the `admin` role in each new project, otherwise the site cannot connect to it. As a command:
  `openstack role add --project <project> --user admin admin`
- Nova enforces the quota. When it is reached, the form shows an error message.

## Notes for Person 3

- Add the new operations (list, start, stop, delete) to the `Cloud` interface in `cloud.go`, then write each of them in both `fake.go` and `openstack.go`. Go does not compile if one is missing.
- In `openstack.go`, call `c.connect(ctx, project)` first and use the returned `nova` client with Gophercloud's `servers` package.
- The admin account can see everyone's servers. Before starting, stopping or deleting a server, use `GetServer` to check that it belongs to the project.
- Servers that failed (`ERROR`) also count towards the quota, so they must be listed and deletable.

## Connecting to DevStack

1. For the Ubuntu option, add this to `local.conf` before running `stack.sh` (CirrOS is included by default):

   ```
   IMAGE_URLS="https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img"
   ```

2. Copy `/etc/openstack/clouds.yaml` from the DevStack machine into this folder. It contains the admin password, so do not commit it (it is in `.gitignore`).
3. Start the site in real mode:

   ```
   CLOUD=openstack go run .                  # Linux, macOS
   $env:CLOUD="openstack"; go run .          # Windows PowerShell
   ```

4. Create a server with CirrOS and Small, and check that it appears in the `demo` project in Horizon.

The site uses DevStack's `shared` network, because only the `demo` project can see the `private` network. If `openstack network list` does not show `shared`, set the `NETWORK` environment variable to another network name.

DevStack's default security group blocks ping and SSH from outside. This does not mean that the setup failed.
