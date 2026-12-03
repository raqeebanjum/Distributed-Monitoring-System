# Distributed Monitoring System

[![CI](https://github.com/raqeebanjum/distributed-monitoring-system/actions/workflows/ci.yml/badge.svg)](https://github.com/raqeebanjum/distributed-monitoring-system/actions/workflows/ci.yml)

Self-hosted, distributed uptime monitoring in Go. A central server stores the
checks you want to watch. Small agents on different machines run those checks
and report back, so one agent's bad network does not look like an outage. The
server combines the results into up/down state, shows a dashboard, and sends
Discord alerts.

![Dashboard](docs/dashboard.png)

## How it works

![Architecture](docs/diagram.png)

Agents connect outward to the gateway, which means they work behind NAT and
firewalls without opening a port. The gateway is the only published port. It
applies rate limits and a cheap credential check, then proxies to the server,
which does the real authentication. Everything the server needs lives in a
single SQLite file.

A check is `up` when at least one agent has a fresh successful result. It turns
`down` only when every fresh agent has failed twice in a row, which is what
keeps one agent's network problem from marking a working service as down. A
result is fresh if it is newer than twice the check's interval.

## Quick start

You need Docker with Compose, and a machine that stays on.

1. Clone the repo and prepare the environment:

   ```bash
   git clone https://github.com/raqeebanjum/distributed-monitoring-system.git
   cd distributed-monitoring-system/deploy
   cp .env.example .env
   ```

2. Edit `deploy/.env`:

   - `ADMIN_PASSWORD`: pick a password.
   - `SESSION_SECRET`: at least 32 characters. `openssl rand -hex 32` prints a good one.
   - `PUBLIC_URL`: the address other machines will use, for example
     `http://192.168.1.50:8080`. On macOS, `ipconfig getifaddr en0` prints your
     LAN address. Do not use `localhost` here unless every agent runs on this
     machine.
   - Leave `COOKIE_SECURE=false` while you are on plain HTTP.

3. Start the stack:

   ```bash
   docker compose up -d --build
   ```

4. Open `PUBLIC_URL` in a browser and log in with `ADMIN_USER` and
   `ADMIN_PASSWORD`.

5. Add an agent. Go to **Agents**, click **Add agent**, give it a name, and copy
   the command it shows. Run it on the machine you want to monitor from:

   ```bash
   docker run -d --name monitor-agent --restart unless-stopped \
     -e SERVER_URL=http://192.168.1.50:8080 \
     -e AGENT_KEY=<generated key> \
     ghcr.io/raqeebanjum/distributed-monitoring-system-agent:latest
   ```

   The key is shown once. If you lose it, delete the agent and create another.

6. Add a check. Go to **Checks**, click **Add check**, and fill in the URL,
   interval, timeout and expected status. Tick one or more agents and save. The
   dashboard table refreshes itself every five seconds.

To stop the stack, run `docker compose down`. The database lives in a named
volume and survives. `docker compose down -v` deletes it.

## Configuration

### Server

| Variable | Default | Meaning |
|---|---|---|
| `LISTEN_ADDR` | `:6767` | Address the server listens on. Compose sets this. |
| `DB_PATH` | `/data/monitor.db` | SQLite file. Compose mounts the volume at `/data`. |
| `ADMIN_USER` | required | Admin username. |
| `ADMIN_PASSWORD` | required | Admin password. |
| `SESSION_SECRET` | required | Signs session cookies. At least 32 characters. |
| `COOKIE_SECURE` | `false` | Set `true` when the dashboard is served over HTTPS. |
| `PUBLIC_URL` | `http://localhost:8080` | Used in the generated agent command. |
| `WEBHOOK_URL` | empty | Discord webhook for alerts. Empty disables them. |

### Gateway

| Variable | Default | Meaning |
|---|---|---|
| `LISTEN_ADDR` | `:8080` | Public listen address. |
| `UPSTREAM_URL` | `http://server:6767` | Where the server lives. |
| `RATE_PER_MINUTE` | `120` | General limit per client IP. |
| `LOGIN_RATE_PER_MINUTE` | `5` | Limit for `POST /login` per client IP. |
| `TRUST_PROXY` | `false` | Read the client IP from `X-Forwarded-For`. |

### Agent

| Variable | Default | Meaning |
|---|---|---|
| `SERVER_URL` | required | Public URL of the gateway. |
| `AGENT_KEY` | required | The key shown when the agent was created. |
| `POLL_SECONDS` | `30` | How often to fetch the assigned checks. |

## Alerts

Set `WEBHOOK_URL` to a Discord webhook to get a message when a check goes down
or recovers. The message contains the check name, the new state, and the time.
Each change sends exactly one message, no matter how many agents report the
same failure. A brand new check that is first discovered as `up` does not send
anything.

## Troubleshooting

**The agent shows offline.** `SERVER_URL` must be the gateway address as seen
from the agent's machine, usually the server's LAN IP and port 8080. Agents do
not use the server's private port 6767. If the key was copied incorrectly or
was revoked, the agent logs 401 responses; create a new agent and use its key.

**A check stays on unknown.** Either no agent is assigned, or no agent has
reported within twice the check interval. Look at the agent's log. A 401 means
a bad key. A connection error means the gateway address is wrong or blocked.

**The browser or API returns 401.** The session has expired, or the agent key
is wrong. Log in again for the dashboard. For an agent, check `AGENT_KEY`.

**Requests return 429.** The gateway rate limit was hit. The general limit is
120 requests per minute per IP, and login is limited to 5 per minute. Wait a
minute. Restarting the gateway clears the in-memory counters.

**The server will not start.** It refuses to run without `ADMIN_USER`,
`ADMIN_PASSWORD`, and a `SESSION_SECRET` of at least 32 characters. Run
`docker compose logs server` to see the exact message.

**A site opens in your browser but the check is down.** The checker has no
cookies or browser session. Login pages, bot protection, more than five
redirects, and slow responses will fail it. The result's error text says what
happened.

## Security notes

This version speaks plain HTTP. Keep it on a network you trust, or put it
behind a TLS reverse proxy and set `COOKIE_SECURE=true`. The gateway is the only
exposed port; the server is reachable only on the Compose network. The admin
password and session secret come from environment variables, agent keys are
stored as SHA-256 hashes, and the session cookie is HttpOnly with SameSite=Lax.

## Development

```bash
go build ./...
go vet ./...
go test ./...
```

The server and gateway images build locally through Compose. To build the agent
image yourself:

```bash
docker build -f Dockerfile.agent -t distributed-monitoring-system-agent:local .
```

CI runs the checks on every push and pull request. Pushing a tag that starts
with `v` builds and publishes all three images for `linux/amd64` and
`linux/arm64` to `ghcr.io/raqeebanjum/distributed-monitoring-system-*`,
tagged with the version and `latest`.

## License

MIT. See [LICENSE](LICENSE).
