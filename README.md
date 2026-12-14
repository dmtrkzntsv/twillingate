<p align="center">
  <img src="docs/logo.svg" width="140" alt="An iceberg, most of it below the waterline">
</p>

<h1 align="center">twillingate</h1>

<p align="center"><em>Named after <a href="https://en.wikipedia.org/wiki/Twillingate">Twillingate</a>,
the Canadian town where tourists come to watch icebergs —
this one surfaces the insights beneath your data.</em></p>

Web, app and product analytics you host yourself: one Go binary, a SQLite file
for settings and plain files for events. Cookieless by default. It is built to
be driven by an AI agent over MCP: the agent wires tracking into your code,
answers questions from the data and builds the dashboards served at `/app/`.

## Install

The quickest way: give a coding agent a shell on your server and say *Install
twillingate on this server following
https://github.com/dmtrkzntsv/twillingate/blob/main/docs/deployment.md*. By hand:

```bash
curl -fsSLO https://raw.githubusercontent.com/dmtrkzntsv/twillingate/main/deploy/compose/docker-compose.yml
docker compose up -d
curl -s localhost:8080/healthz     # {"status":"ok"}
# Optional, your agent can do both: a project and its ingest key (prints the snippet to paste)
docker compose exec twillingate twillingate project create -name myapp -origin https://myapp.com
docker compose exec twillingate twillingate key issue -project-id 1 -label web
```

Without Docker, on a Linux host with systemd (then `sudo systemctl start twillingate`):

```bash
curl -fsSL https://raw.githubusercontent.com/dmtrkzntsv/twillingate/main/deploy/systemd/install.sh | sudo bash
```

Put Caddy, nginx or a Cloudflare tunnel in front of port 8080: web agents (claude.ai, ChatGPT, Gemini) need HTTPS.

## Connect your agent

Mint the console token, set it with a password and the public address, restart
(compose shown; systemd in [The console](docs/deployment.md#the-console)):

```bash
docker compose exec twillingate twillingate keygen -console   # prints CONSOLE_AUTH_DSN=token://ar_…
echo "CONSOLE_AUTH_DSN='token://ar_…?password=<choose one>'" >> .env
echo "INGEST_URL=https://twillingate.example.com" >> .env
docker compose up -d
```

Add `https://twillingate.example.com/mcp` to your agent and sign in with that password:

- **claude.ai, Claude Desktop:** Settings → Connectors → Add custom connector; leave the client id and secret empty.
- **Claude Code:** `claude mcp add --transport http twillingate https://twillingate.example.com/mcp`, then `/mcp` → Authenticate.
- **ChatGPT, Gemini, Codex:** add it as an MCP server with OAuth.

The same password opens the dashboards at `/app/`. A connected agent reads and
manages every project: treat the token and the password as admin credentials.

## Ask your agent

**To integrate it:** in your site's or app's repository, say *Add twillingate
analytics to my site.* It creates the project (which comes with its ingest key), calls
`integration_guide` and wires the SDK (or the `/ingest/events` calls) into your code.

**For the numbers:** "how many visitors did myapp get last week, by country?" It answers from the
data and builds a dashboard when you want one to keep. SQL questions need the optional
[external SQL engine](docs/deployment.md#external-sql-engine).

## Back it up

Back up two things: the SQLite file (settings) and the `data/` directory beside it, where every
event is a file. See [Back up and restore](docs/deployment.md#back-up-and-restore).

## Documentation

| Page | Covers |
| --- | --- |
| [docs/twillingate.md](docs/twillingate.md) | Projects, the SDK, the event model, the wire format, querying. Served to agents as `docs://twillingate`. |
| [docs/reporting.md](docs/reporting.md) | Building dashboards. Served as `docs://reporting`. |
| [docs/deployment.md](docs/deployment.md) | Install, configuration, the console, upgrades, backups. Served as `docs://deployment`. |
| [docs/litestream.md](docs/litestream.md) | Continuous backup of the database (not the event files) with litestream. |

## Development

```bash
make build       # one static binary (needs Go and Node 22)
make run         # local server on 127.0.0.1:8080 with a dev project
make check       # what pull request CI runs
```

Commits follow Conventional Commits; releases follow semver. See [CLAUDE.md](CLAUDE.md).

## License

[AGPL-3.0-only](LICENSE). The browser SDK in [`sdk/`](sdk/) and the [Plausible shim](docs/plausible/) are [MIT](sdk/LICENSE).
