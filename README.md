# CENG 459 Term Project: Cloud Service Provider on OpenStack

A small cloud provider built on OpenStack. Customers sign up on the website and fill in a form to get a server. The app creates it in OpenStack for them.

**Assignment** (additional points, topic 2, 3 students):

> Develop a Top Level User Management Service on top of Openstack services to be utilized as a Cloud Service Provider.
> Automate the User Defined Infrastructure Specifications to be realized by the Openstack in a similar manner as commercial systems.

**Status:** Customer accounts, server creation and server management work in demo mode. The OpenStack requests are covered by mock tests. A live DevStack test confirmed that sign-up creates a project in Horizon, two servers created from the app appear in that project, and the app blocks a third server. Another live test confirmed that a customer can list, stop, start and delete a server, and cannot reach the server of another customer.

## Work division

Everyone writes both the pages and the backend of their own feature.

| | Accounts | Infrastructure creation | Infrastructure management |
|---|---|---|---|
| **Who** | Kamil Berk Ünsal | Doğukan Sağlık | Alperen Gül |
| **Tasks** | Sign-up and login pages<br>Automatic Keystone project and user for each new customer<br>Customer quota (for example, at most 2 servers) | "Create server" form: name, plan (Small/Medium), operating system<br>Automatic server creation in OpenStack from the form, on DevStack's ready-made network<br>Waiting until setup finishes, and error messages | "My servers" page: list, status, IP address<br>Start, stop and delete<br>Customers see only their own servers |
| **Done when** | A new customer's project is visible in Horizon | Submitting the form sets up the server by itself | A server can be stopped and deleted from the website |

**Together:** DevStack installation, database tables, integration and testing, report and presentation (everyone writes their own section).

## Running the site

Requires Go 1.26 or later (https://go.dev/dl).

```
go run .
```

Open http://localhost:8080, create an account, and sign in to create a server. Demo accounts, sessions and servers are stored in memory and reset when the app restarts. Run `go test ./...` to test the account and server flows.

Each customer can create two servers. In demo mode, a third submission shows the quota error. Names such as `quota-1` and `fail-1` also let you trigger the quota and setup error screens. `big-1` with the Small plan shows the message for a plan that is too small.

## How server creation works

1. `create_server.go` checks the submitted form.
2. `openstack.go` looks up the plan, image and network in OpenStack and asks Nova to create the server. Nova answers with an id right away and builds the server in the background.
3. The browser shows a waiting page that asks for the status every 2 seconds. `BUILD` means keep waiting, `ACTIVE` shows the IP address and `ERROR` shows what went wrong.

If the request is rejected, the form shows the reason and keeps what the customer entered. A reached quota returns HTTP 409. A plan with less memory or disk than the image needs returns HTTP 400. We ran into the second case in the live test: the ARM64 CirrOS image needs 1 GB of RAM, so Small is not enough for it.

There is no server table in a database. The status always comes from Nova.

Doğukan Sağlık's report on this part: [PDF](report/server-creation-and-provisioning.pdf), [Word](report/server-creation-and-provisioning.docx).

| File | Purpose | Changed by |
|---|---|---|
| `main.go` | Starts the site, defines the addresses | Everyone |
| `accounts.go` | Sign-up, sign-in and sign-out | Kamil Berk Ünsal |
| `session.go` | Sessions and access to server pages | Kamil Berk Ünsal |
| `openstack_accounts.go` | Keystone account provisioning and project quotas | Kamil Berk Ünsal |
| `create_server.go` | Form, input checks, waiting page | Doğukan Sağlık |
| `my_servers.go` | "My servers" page, start, stop and delete | Alperen Gül |
| `cloud.go` | Cloud operations, plans and errors | Everyone |
| `openstack.go` | Real OpenStack connection ([Gophercloud](https://github.com/gophercloud/gophercloud)) | Doğukan Sağlık and Alperen Gül |
| `fake.go` | Fake cloud for working without DevStack | Everyone |
| `templates/`, `static/` | Pages | Everyone |

## Adding a page

Everyone creates their own `.go` file (such as `accounts.go` or `my_servers.go`) that starts with `package main`.

1. Write the page:

   ```go
   func (s *Site) signupForm(w http.ResponseWriter, r *http.Request) {
       s.page(w, r, http.StatusOK, "signup.html", nil)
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

## Customer accounts

- Sign-up creates a Keystone project and user named `customer-<username>` in the Default domain. The customer gets the `member` role and the app's admin gets the `admin` role on that project.
- Sign-in verifies the password with Keystone. The site keeps the returned project ID in an in-memory session that expires after 12 hours. The browser cookie carries a random session token.
- All routes mounted on the `servers` mux require a session. Use `currentProject(r)` to get the customer project ID when calling the cloud backend.
- The default quota mode uses Nova's project quota API to set `instances=2`. For DevStack configured with `NOVA_USE_UNIFIED_LIMITS=True`, run the app with `NOVA_QUOTA_MODE=unified`. The unified mode uses the admin's system role and the Nova `servers` registered limit for the region in `clouds.yaml`. [DevStack Nova setup](https://github.com/openstack/devstack/blob/master/lib/nova), [Nova unified limits](https://docs.openstack.org/nova/latest/admin/unified-limits.html).

## Managing servers

- `/servers` lists the customer's servers with their status and IP address, and opens after sign-in. Failed servers are listed too, because they count towards the quota until they are deleted.
- **Start** is offered for stopped servers and **Stop** for running ones. **Delete** asks for confirmation first.
- Nova accepts these requests right away and does the work in the background. Meanwhile its `task_state` field says what is happening, for example `powering-off`. The page shows this as "Stopping" and reloads every 3 seconds until the change is done.
- The app connects with the admin account, which can change everyone's servers. So `openstack.go` first reads the server and checks that it belongs to the customer's project. Another customer's server returns HTTP 404, as if it did not exist.
- If the server's state does not allow the action, Nova answers with HTTP 409 and the page explains it.

Alperen Gül's report on this part: [PDF](report/server-management.pdf), [Word](report/server-management.docx).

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

4. Sign up as a new customer. In Horizon, sign in as an administrator and look for `customer-<username>` under **Identity → Projects**.
5. Sign in to the site as the new customer and create two CirrOS servers. Use the Medium plan if your CirrOS image requires 1 GB of RAM. Verify that both servers appear under the customer project in Horizon and that the site shows a quota error for a third server.
6. On **My servers**, stop a server and start it again, then delete it. Verify each step in Horizon.

The site uses DevStack's `shared` network, because only the `demo` project can see the `private` network. If `openstack network list` does not show `shared`, set the `NETWORK` environment variable to another network name.

If every server fails on an ARM machine and the `n-cpu` log says `CPU mode 'host-passthrough' ... is not supported by hypervisor`, set `cpu_mode = custom` and `cpu_models = cortex-a57` under `[libvirt]` in `/etc/nova/nova-cpu.conf` and run `sudo systemctl restart devstack@n-cpu`.

DevStack's default security group blocks ping and SSH from outside. This does not mean that the setup failed.
