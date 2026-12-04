# Distributed Monitoring System

[![CI](https://github.com/raqeebanjum/distributed-monitoring-system/actions/workflows/ci.yml/badge.svg)](https://github.com/raqeebanjum/distributed-monitoring-system/actions/workflows/ci.yml)

A self-hosted uptime monitor that checks from more than one place. The server
stores your checks, small agents on different machines run them, and the server
decides whether each check is up based on what the fresh agents reported.

A normal uptime monitor runs from one network, so its own connection problems
look like your outages. Here, a check assigned to three agents stays up while
two of them can still reach the service. You get a dashboard, a JSON API, and
Discord alerts.

![Dashboard](docs/dashboard.png)

## Contents

- [What this is](#what-this-is)
- [How it works](#how-it-works)
- [Before you start](#before-you-start)
- [Install the server](#install-the-server)
- [Add an agent](#add-an-agent)
- [Add a check](#add-a-check)
- [How state is decided](#how-state-is-decided)
- [Alerts](#alerts)
- [Configuration reference](#configuration-reference)
- [Day-two operations](#day-two-operations)
- [Troubleshooting](#troubleshooting)
- [Security](#security)
- [Limits](#limits)
- [Development](#development)
- [License](#license)

## What this is

The server and gateway run on one always-on machine. Every machine you want to
check from runs a small agent container. The agent makes only outbound
connections, so it works behind NAT without a port forward.

You add a check once and assign it to any number of agents. Each agent runs it
on its own timer and posts every result. The server keeps the results, computes
one up/down verdict per check, and sends an alert when that verdict changes.

Good fits: a home lab, a few small servers, a service that must be reachable
from both home and a remote network. It is not a replacement for a global
monitoring service with dozens of vantage points.

## How it works

![Architecture](docs/diagram.png)

There are four moving parts:

- **Gateway.** The only public port. It rate limits each client IP, checks that
  a request carries a credential before bothering the server, logs every
  request, and proxies to the server.
- **Server.** Handles login, the JSON API, the web pages, the scheduler that
  decides up/down, the notifier, and the hourly cleanup of old results.
- **Agents.** Poll for the checks assigned to them, run them locally, and post
  the results back. They never accept incoming connections.
- **SQLite.** One file with checks, agents, assignments, results and current
  state. It lives in a Docker volume.

The server does the real authentication. The gateway's credential check is only
a cheap filter. Admin pages and admin API routes need a signed session cookie.
Agent routes need a bearer key, and only the SHA-256 hash of that key is stored.

## Before you start

You need:

- Docker with the Compose plugin. Docker Desktop on macOS or Windows, or Docker
  Engine 24+ with `docker compose` on Linux.
- A host that stays on. When this machine sleeps or shuts down, the monitor is
  down and no alerts are sent.
- A fixed address for that host on your network. Set a DHCP reservation in your
  router so the address survives reboots. You will use it in `PUBLIC_URL` and in
  every agent's `SERVER_URL`.
- Port 8080 reachable from the machines that run agents and from the browser you
  use. Port 6767 must not be exposed; Compose keeps it private.
- Optional: a Discord webhook URL for alerts.

Agents need outbound access to the gateway, and outbound access to whatever they
check. A public HTTPS check also needs working DNS and CA certificates, which
the agent image includes.

## Install the server

### 1. Get the code and create the environment file

```bash
git clone https://github.com/raqeebanjum/distributed-monitoring-system.git
cd distributed-monitoring-system/deploy
cp .env.example .env
```

### 2. Edit `deploy/.env`

| Variable | What to put there |
|---|---|
| `ADMIN_USER` | The username you will log in with. `admin` is fine. |
| `ADMIN_PASSWORD` | A real password. It protects the whole dashboard and API. |
| `SESSION_SECRET` | At least 32 characters of random text. `openssl rand -hex 32` prints one. |
| `PUBLIC_URL` | The address agents and browsers will use, for example `http://192.168.1.50:8080`. |
| `COOKIE_SECURE` | `false` on plain HTTP. Set `true` only when you put the dashboard behind HTTPS. |
| `WEBHOOK_URL` | Optional Discord webhook. Leave empty to disable alerts. |

Find the host's LAN address:

```bash
# macOS, usually Wi-Fi
ipconfig getifaddr en0

# Linux
hostname -I
```

Do not put `localhost` in `PUBLIC_URL` unless every agent runs on the same
machine. The dashboard copies this value into the agent command, and `localhost`
inside another machine or container points at itself.

### 3. Start the stack

```bash
docker compose up -d --build
```

The first build takes a couple of minutes. The server and gateway images are
built locally. Check what is running:

```bash
docker compose ps
docker compose logs --tail=50 server gateway
```

You want the gateway `Up` with `0.0.0.0:8080->8080/tcp`, and the server `Up` with
only `6767/tcp` listed. No host port on the server is intentional.

If this is macOS, allow incoming connections for Docker when the system asks.

### 4. Log in

Open `PUBLIC_URL` in a browser. You should land on the login page. Use
`ADMIN_USER` and `ADMIN_PASSWORD`. A wrong password shows an error; a correct one
takes you to the dashboard.

The dashboard has three counters, a table of checks, and a logout button. The
table refreshes itself every five seconds. The counters update when the page
loads. The Checks and Agents pages do not poll; reload them to refresh.

### 5. Confirm the server is not public

From another machine on the network:

```bash
curl -I http://192.168.1.50:8080/login     # 200 from the gateway
curl --max-time 3 http://192.168.1.50:6767 # refused, the server is private
```

If the second command connects, something else is listening on 6767 or you
changed the Compose port mapping. Remove that mapping.

## Add an agent

An agent is a machine that runs checks. One agent per machine is usually enough.
You can assign one check to several agents.

1. In the dashboard, open **Agents** and click **Add agent**.
2. Give it a name you will recognize, such as `macbook` or `home-server`.
3. Click **Create**. The dialog shows a `docker run` command with the key already
   filled in. Copy it now. The key is shown once and only its hash is stored.
4. Run the command on that machine:

   ```bash
   docker run -d --name monitor-agent --restart unless-stopped \
     -e SERVER_URL=http://192.168.1.50:8080 \
     -e AGENT_KEY=<key from the dialog> \
     ghcr.io/raqeebanjum/distributed-monitoring-system-agent:latest
   ```

   The dashboard fills in `SERVER_URL` from `PUBLIC_URL`, so normally you can
   paste the generated command as is. Quote the key if your shell needs it.

5. Reload the Agents page. The agent should show **online** after its first poll,
   which happens immediately. It stays online while it has checked in within the
   last 90 seconds.

The agent polls every 30 seconds by default. Keep `POLL_SECONDS` below 90 or the
agent will appear offline between polls.

### Agent notes

- The container name is `monitor-agent`. Running the command twice fails because
  the name is taken. Remove the old container first if you are replacing it.
- `--restart unless-stopped` brings the agent back after a reboot.
- The agent only makes outbound requests. You do not need a port forward.
- If you lose the key, delete the agent in the dashboard and create a new one.
  Assignments to the old agent are lost, so reassign its checks.
- On the same machine as the server, the container can still reach the gateway
  at the LAN address. Do not use `localhost` unless the agent runs outside
  Docker on that host.
- The agent logs to stdout. `docker logs monitor-agent` shows every check it
  starts, every result, and any failed post.

## Add a check

Open **Checks** and click **Add check**.

| Field | Meaning | Sensible start |
|---|---|---|
| Name | Label on the dashboard. | `example.com` |
| URL | Absolute `http://` or `https://` URL. | `https://example.com` |
| Interval | Seconds between runs. | `60` |
| Timeout | Seconds before the request is abandoned. | `10` |
| Expected | The status code that means up. | `200` |
| Agents | Where the check runs. Tick at least one. | your agents |

Click **Save**. The check appears as **unknown** until results arrive, which
takes one agent poll plus one check run.

A few things worth knowing:

- `Expected` can be `404` if you want a missing page to count as healthy. Any
  other status is a failure, with no connection error attached.
- Redirects are followed, up to five. The expected code is compared with the
  final response.
- A check finishes when response headers arrive. The body is not downloaded, so
  latency is time to first response, not full page load.
- HTTPS certificates are verified. A self-signed certificate fails. Fix the
  certificate rather than expecting the agent to ignore it.
- A check assigned to no agents stays unknown.
- Editing a check updates the agents on their next poll. They restart that check
  with the new definition.
- Deleting a check deletes its results too. Agents stop running it within one
  poll.

You can assign the same check to agents in different networks. That is the
useful part: an outage that only one agent sees is usually that agent's network,
not your service.

## How state is decided

Each check has one state: `up`, `down` or `unknown`.

For every agent assigned to the check, the server looks at that agent's latest
result and the one before it:

- A result is **fresh** if it is newer than twice the check interval. With a
  60-second interval, a result older than 120 seconds is stale.
- A fresh agent is **failing** if its last two results both failed.

The verdict:

1. If no agent has a fresh result, the check is **unknown**.
2. If at least one fresh agent's latest result is ok, the check is **up**.
3. Otherwise, if every fresh agent is failing, the check is **down**.
4. If the fresh evidence is not strong enough, the previous state stays. One
   failed result after a success is a blip, not a state change.

An example with two agents and a 60-second interval:

- Both report ok: up.
- Agent A fails once, agent B is ok: still up.
- Agent A fails twice, agent B is still ok: still up, one fresh success wins.
- Agent B goes quiet for more than 120 seconds while A keeps failing: down.
- Agent A succeeds once: up again.
- Both go quiet for more than 120 seconds: unknown.

This is why a check can take two intervals to turn down, and why `unknown` is not
the same as `down`. Unknown means nobody has recent evidence. Down means the
fresh agents that did report are all failing.

Agent online status is separate. An agent is online when its last poll or
heartbeat is within 90 seconds. An offline agent contributes stale results, so
after twice the check interval its results stop counting.

## Alerts

Alerts go to a Discord webhook. To set one up:

1. In Discord, open the server settings for your test server.
2. Go to **Integrations**, then **Webhooks**, and create a new webhook for a
   channel. Copy its URL.
3. Put the URL in `deploy/.env`:

   ```dotenv
   WEBHOOK_URL=https://discord.com/api/webhooks/...
   ```

4. Recreate the server so it reads the new value:

   ```bash
   docker compose up -d --force-recreate server
   ```

`docker compose restart` does not reload environment variables.

What gets sent:

- A message when a check goes from **up to down**.
- A message when a check goes from **down to up**.
- Nothing when a new check is first discovered as up.
- Nothing when a check goes from unknown to down.
- Exactly one message per change, even when several agents report the same
  failure. State updates are serialized and only a real change triggers a send.

The message names the check, the new state, and the time in UTC:

```
**local target** is down as of 2026-12-03T03:18:53Z
```

Alerts are sent in the background with a five-second timeout. A failed webhook
is logged and dropped; there are no retries. If the server itself is down, no
alerts are sent, which is the usual failure mode of a self-hosted monitor.

To test: make sure the check is currently up, stop the service it watches, wait
two intervals, and check Discord. Start the service again and wait one interval
for the recovery message.

## Configuration reference

### Server

| Variable | Default | Meaning |
|---|---|---|
| `LISTEN_ADDR` | `:6767` | Address the server listens on. Compose sets this. |
| `DB_PATH` | `/data/monitor.db` | SQLite file. Compose mounts the volume at `/data`. |
| `ADMIN_USER` | required | Admin username. |
| `ADMIN_PASSWORD` | required | Admin password. |
| `SESSION_SECRET` | required | Signs session cookies. At least 32 characters. |
| `COOKIE_SECURE` | `false` | Set `true` behind HTTPS. |
| `PUBLIC_URL` | `http://localhost:8080` | Used in the generated agent command. |
| `WEBHOOK_URL` | empty | Discord webhook for alerts. Empty disables them. |

The server refuses to start if `ADMIN_USER` is empty, `ADMIN_PASSWORD` is empty,
or `SESSION_SECRET` is shorter than 32 characters.

### Gateway

| Variable | Default | Meaning |
|---|---|---|
| `LISTEN_ADDR` | `:8080` | Public listen address. |
| `UPSTREAM_URL` | `http://server:6767` | Where the server lives. |
| `RATE_PER_MINUTE` | `120` | General limit per client IP. |
| `LOGIN_RATE_PER_MINUTE` | `5` | Limit for `POST /login` per client IP. |
| `TRUST_PROXY` | `false` | Read the client IP from `X-Forwarded-For`. |

Turn on `TRUST_PROXY` only when the gateway sits behind a reverse proxy you
control. Otherwise anyone can send that header and dodge the per-IP limits.

### Agent

| Variable | Default | Meaning |
|---|---|---|
| `SERVER_URL` | required | Public URL of the gateway. |
| `AGENT_KEY` | required | The key shown when the agent was created. |
| `POLL_SECONDS` | `30` | How often to fetch assigned checks and send a heartbeat. |

## Day-two operations

### Logs

```bash
cd deploy
docker compose logs -f server gateway
docker logs monitor-agent
```

The gateway logs one line per request with method, path, status, duration and
client IP. The server logs state changes, failed webhooks, and cleanup runs.

### Restart, recreate, upgrade

```bash
# Restart the containers without rebuilding or reloading .env
docker compose restart

# Apply .env changes
docker compose up -d --force-recreate server gateway

# Upgrade the server and gateway after pulling new code
git pull
docker compose up -d --build
```

The database lives in a named volume, so upgrades and restarts preserve it.

Update an agent by pulling the image and recreating the container with the same
key:

```bash
docker pull ghcr.io/raqeebanjum/distributed-monitoring-system-agent:latest
docker rm -f monitor-agent
# then run the same docker run command as before
```

`docker restart` does not pull a new image.

### Back up the database

The database is one SQLite file in the `monitor-data` volume. Stop the stack
first so nothing is written during the copy:

```bash
cd deploy
mkdir -p "$HOME/monitor-backups"
docker compose stop
docker run --rm \
  -v distributed-monitoring_monitor-data:/data:ro \
  -v "$HOME/monitor-backups":/backup \
  alpine sh -c "tar czf /backup/monitor-$(date +%F).tar.gz -C /data ."
docker compose start
```

If the volume name is different, check it with:

```bash
docker volume ls | grep monitor-data
```

Restore:

```bash
cd deploy
docker compose stop
docker run --rm \
  -v distributed-monitoring_monitor-data:/data \
  -v "$HOME/monitor-backups":/backup \
  alpine sh -c "rm -rf /data/* && tar xzf /backup/monitor-2026-12-03.tar.gz -C /data && chown -R 10001:10001 /data"
docker compose start
```

The archive preserves the non-root owner of the files, so the server can keep
writing after a restore. Backups contain check definitions, results and agent
key hashes. Treat them like any other private data.

If you restore into a volume Docker Compose did not create, for example on a
new machine, Compose may warn that the volume already exists. The stack still
uses it. The `chown` in the restore command puts the files back under the
server's user.

### Change the admin password

Edit `ADMIN_PASSWORD` in `deploy/.env`, then:

```bash
docker compose up -d --force-recreate server
```

Existing sessions stay valid until they expire (24 hours). To sign everyone out
immediately, change `SESSION_SECRET` too and recreate the server.

### Rotate an agent key

Delete the agent in the dashboard and create a new one. Copy the new key,
recreate its container with the new `AGENT_KEY`, then reassign its checks. The
old key stops working as soon as the agent is deleted.

### Change PUBLIC_URL or the host address

Update `PUBLIC_URL` in `deploy/.env`, recreate the server, and change the
`SERVER_URL` on every agent to the new address. The generated agent command uses
`PUBLIC_URL`; existing agents keep whatever `SERVER_URL` they were started with.

### Move the stack to another machine

Back up the volume on the old host, clone the repo on the new one, restore the
archive into the new `monitor-data` volume, set `PUBLIC_URL` to the new address,
start the stack, and update each agent's `SERVER_URL`.

### Delete everything

```bash
docker compose down          # stops, keeps the database
docker compose down -v       # stops and deletes the database volume
```

`down -v` cannot be undone. Take a backup first if you might need it.

## Troubleshooting

### The server container exits at startup

```bash
docker compose logs server
```

The usual cause is a missing or short value in `deploy/.env`. `ADMIN_USER`,
`ADMIN_PASSWORD` and a 32+ character `SESSION_SECRET` are required. Fix the
file, then `docker compose up -d --force-recreate server`.

### The login page does not load from another machine

From that machine:

```bash
curl -I http://<server-lan-ip>:8080/login
```

A `200` means the gateway is reachable, so the problem is the browser URL or a
proxy. A timeout or refused connection points at the wrong IP, a firewall, or
Docker Desktop's incoming-connection permission on macOS.

### Login works, but the browser goes straight back to the login page

You are on plain HTTP with `COOKIE_SECURE=true`. The browser refuses to send a
Secure cookie over HTTP. Set `COOKIE_SECURE=false` and recreate the server, or
put the dashboard behind HTTPS.

### The API returns 401

The session expired (24 hours) or the server's `SESSION_SECRET` changed. Log in
again. For an agent, a 401 means the `AGENT_KEY` is wrong or the agent was
deleted; create a new agent and use its key.

### Requests return 429

The gateway rate limit was hit. The general limit is 120 requests per minute per
IP; `POST /login` is limited to 5 per minute. Wait a minute. Restarting the
gateway clears the in-memory counters:

```bash
docker compose restart gateway
```

### The gateway returns 502 right after `up`

The gateway started before the server finished opening the database. Wait a few
seconds and reload. `depends_on` does not wait for application readiness.

### The agent shows offline

Check the agent's own log first:

```bash
docker logs monitor-agent
```

- Connection errors: `SERVER_URL` is wrong or unreachable from that machine.
  Test with `curl -I "$SERVER_URL/login"` on the agent host.
- `401` responses: the key is wrong or was rotated. Recreate the agent.
- No log at all: the container may have exited immediately. Run
  `docker ps -a --filter name=monitor-agent` and read the exit message. Missing
  `SERVER_URL` or `AGENT_KEY` stops the agent immediately.
- The Mac is asleep. Nothing polls while it sleeps.

The Agents page only refreshes on load. Reload it after the agent starts.

### The agent is online but a check stays unknown

Open **Checks** and confirm the check is assigned to that agent. Then check
freshness: with a 60-second interval, the check needs a result newer than 120
seconds. Also confirm the agent is online and not just started.

### A check is down but the site works in my browser

The agent does not have your browser session or cookies. Common causes:

- The page needs a login, or bot protection blocks non-browser requests.
- The expected status is wrong (`204`, `301` or `404` are common on healthy
  services).
- More than five redirects.
- The timeout is shorter than the server's response time.
- DNS or routing from the agent's network is different from yours.
- A self-signed or expired TLS certificate.

The result's error text and status code on the dashboard usually identify which
one it is.

### A check flips between up and down

The endpoint is slow or intermittent near the timeout. Raise the timeout, raise
the interval, or both. A short interval also means a shorter freshness window.

### The agent cannot reach a service on its own host

Inside the agent container, `127.0.0.1` is the container, not the host. Use the
host's LAN address in the check URL, or run the agent with host networking on
Linux (`--network host`). On Docker Desktop, `host.docker.internal` points at
the host, but the LAN address is simpler and works on both platforms.

### Times look like UTC

The server container has no timezone data, so local time inside it is UTC. The
database and alerts use UTC on purpose. If you want the dashboard to show your
zone, the image needs `tzdata` and a `TZ` environment variable; that is not
included in v0.1.

### No alert arrived

- Is `WEBHOOK_URL` set in the file the server is actually reading?
- Did you recreate the server after editing it? `restart` is not enough.
- Was it the first time the check was discovered as up? That sends nothing.
- Did the state actually change from up to down, or was it already down?
- Check `docker compose logs server` for `send webhook` errors.

### The agent image cannot be pulled

The GitHub Container Registry packages are private until you make them public in
the repository's package settings. Alternatively, build the image locally with
`docker build -f Dockerfile.agent -t distributed-monitoring-system-agent:local .`
and use that tag in the `docker run` command.

## Security

Version 0.1 speaks plain HTTP. Run it on a network you trust, or put it behind a
TLS reverse proxy before exposing it beyond your LAN.

If you use a reverse proxy on the same host, bind the gateway to loopback with a
`deploy/docker-compose.override.yml`:

```yaml
services:
  gateway:
    ports:
      - "127.0.0.1:8080:8080"
```

Then a Caddyfile like this one gives you HTTPS and forwards to the gateway:

```
monitor.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Set `PUBLIC_URL=https://monitor.example.com` and `COOKIE_SECURE=true`, then
recreate the server. Keep port 6767 unpublished in every setup.

Other defaults worth knowing:

- Session cookies are HttpOnly, SameSite=Lax, and Secure when `COOKIE_SECURE` is
  true. Sessions last 24 hours.
- Agent keys are 32 random bytes, and only their SHA-256 hashes are stored. A
  copied database does not contain usable agent keys.
- Failed logins are logged with the username and remote address. Passwords are
  never logged.
- The gateway rate limits every client IP and applies a stricter login limit.
- Backups contain check data and agent key hashes. Store them somewhere private.

## Limits

These are deliberate for v0.1:

- One admin account. No users, roles, or registration.
- HTTP and HTTPS checks only. No ping, TCP, or certificate expiry checks.
- No result buffering on the agent. If the agent cannot reach the gateway, that
  result is lost.
- Results are kept for seven days, then deleted hourly.
- No response-time graphs and no public status page.
- No pause button. Delete a check to stop it, or use the API to set
  `"enabled": false`.
- Discord is the only alert channel.
- Agents poll. There are no WebSockets or push updates.
- SQLite on one host. No clustering or high availability.
- Plain HTTP unless you put a TLS proxy in front.

## Development

```bash
go build ./...
go vet ./...
go test ./...
```

The code is split into `cmd/server`, `cmd/gateway`, `cmd/agent`, and `internal/`
packages for the store, API, auth, scheduler, notifier, checker and web pages.
Templates live in `web/templates` and are embedded in the binary.

Run the pieces without Docker:

```bash
# terminal 1
DB_PATH=./monitor.db LISTEN_ADDR=127.0.0.1:6767 \
ADMIN_USER=admin ADMIN_PASSWORD=secret \
SESSION_SECRET=$(openssl rand -hex 32) \
PUBLIC_URL=http://127.0.0.1:8080 \
go run ./cmd/server

# terminal 2
UPSTREAM_URL=http://127.0.0.1:6767 LISTEN_ADDR=:8080 go run ./cmd/gateway

# terminal 3, after creating an agent in the dashboard
SERVER_URL=http://127.0.0.1:8080 AGENT_KEY=<key> go run ./cmd/agent
```

Build the images yourself with `docker build -f Dockerfile.server .`,
`Dockerfile.gateway` and `Dockerfile.agent`.

CI runs the checks on every push and pull request. Pushing a tag that starts
with `v` builds and publishes all three images for `linux/amd64` and
`linux/arm64` to `ghcr.io/raqeebanjum/distributed-monitoring-system-*`, tagged
with the version and `latest`.

## License

MIT. See [LICENSE](LICENSE).
