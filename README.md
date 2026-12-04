# Distributed Monitoring System

[![CI](https://github.com/raqeebanjum/distributed-monitoring-system/actions/workflows/ci.yml/badge.svg)](https://github.com/raqeebanjum/distributed-monitoring-system/actions/workflows/ci.yml)

Self-hosted uptime monitoring from more than one place. A server stores your
checks, small agents run them on different machines, and the server combines
their results into up/down state. It has a dashboard and sends Discord alerts.

![Dashboard](docs/dashboard.png)

## How it works

![Architecture](docs/diagram.png)

Agents poll the gateway. The gateway is the only public port and proxies to the
server. The server keeps everything in SQLite and sends the alerts.

## Quick start

You need Docker with Compose and a machine that stays on.

1. Clone and create the config file:

   ```bash
   git clone https://github.com/raqeebanjum/distributed-monitoring-system.git
   cd distributed-monitoring-system/deploy
   cp .env.example .env
   ```

2. Edit `deploy/.env`:

   - `ADMIN_PASSWORD`: your password.
   - `SESSION_SECRET`: at least 32 characters. `openssl rand -hex 32` prints one.
   - `PUBLIC_URL`: the host's LAN address, for example `http://192.168.1.50:8080`.
   - Leave `COOKIE_SECURE=false` while you are on HTTP.

3. Start the stack:

   ```bash
   docker compose up -d --build
   ```

4. Open `PUBLIC_URL` and log in with `ADMIN_USER` and `ADMIN_PASSWORD`.

Only port 8080 is published. The server's own port stays on the Compose network.

## Add an agent

Open **Agents**, click **Add agent**, and run the command it shows on the machine
you want to check from:

```bash
docker run -d --name monitor-agent --restart unless-stopped \
  -e SERVER_URL=http://192.168.1.50:8080 \
  -e AGENT_KEY=<key from the dashboard> \
  ghcr.io/raqeebanjum/distributed-monitoring-system-agent:latest
```

The key is shown once. If you lose it, delete the agent and create another. The
agent only makes outbound connections, so it works behind NAT. It polls every 30
seconds; keep `POLL_SECONDS` under 90 or it will show offline.

## Add a check

Open **Checks**, click **Add check**, and fill in the URL, interval, timeout,
expected status, and the agents that should run it.

- The check runs every interval seconds on each assigned agent.
- Redirects are followed, up to five.
- The expected status is compared with the final response.
- HTTPS certificates are verified.

A check is **up** when at least one fresh agent has a successful result. It is
**down** only when every fresh agent has failed twice in a row. No fresh results
means **unknown**. One failure after a success does not change the state.

## Alerts

Create a webhook in Discord under **Server Settings > Integrations > Webhooks**,
copy its URL, and put it in `deploy/.env`:

```dotenv
WEBHOOK_URL=https://discord.com/api/webhooks/...
```

Recreate the server so it reads the value:

```bash
docker compose up -d --force-recreate server
```

You get one message when a check goes down and one when it recovers. A new check
that is first seen as up sends nothing.

## Configuration

The values you normally set live in `deploy/.env`:

| Variable | Default | Meaning |
|---|---|---|
| `ADMIN_USER` | required | Dashboard username. |
| `ADMIN_PASSWORD` | required | Dashboard password. |
| `SESSION_SECRET` | required | Signs session cookies. 32+ characters. |
| `PUBLIC_URL` | `http://localhost:8080` | Address used in the generated agent command. |
| `COOKIE_SECURE` | `false` | Set `true` behind HTTPS. |
| `WEBHOOK_URL` | empty | Discord webhook. Empty turns alerts off. |

Agents take `SERVER_URL`, `AGENT_KEY`, and optionally `POLL_SECONDS` (default 30).

The gateway allows 120 requests per minute per IP and 5 login attempts per
minute. Override those with `RATE_PER_MINUTE` and `LOGIN_RATE_PER_MINUTE`.

## Troubleshooting

**Agent offline.** Check `docker logs monitor-agent`. `SERVER_URL` must be the
gateway address as seen from the agent machine, usually the LAN IP and port 8080.
A 401 means the key is wrong or the agent was deleted. The machine running the
agent, or the server, must stay awake.

**Check stays unknown.** No agent is assigned, or no agent has reported within
twice the interval. Reload the Agents page; it does not refresh on its own.

**401 in the browser or API.** The session expired or `SESSION_SECRET` changed.
Log in again.

**429.** Rate limit. Wait a minute. Restarting the gateway clears the counters.

**Server exits at startup.** Run `docker compose logs server`. `ADMIN_USER`,
`ADMIN_PASSWORD`, and a 32+ character `SESSION_SECRET` are required.

**Check down but the site works in a browser.** The agent has no browser session.
Check the expected status, redirects, timeout, DNS, and TLS certificate.

## Notes

- Plain HTTP is the default. Keep it on a trusted network, or put a TLS proxy in
  front and set `COOKIE_SECURE=true`.
- Results are kept for seven days.
- The database is the `monitor-data` volume. `docker compose down` keeps it;
  `docker compose down -v` deletes it.
- One admin, HTTP checks only, no result buffering, no graphs.

## Development

```bash
go build ./...
go vet ./...
go test ./...
```

The images are built by the Dockerfiles and published to ghcr.io on `v*` tags.

## License

MIT. See [LICENSE](LICENSE).
