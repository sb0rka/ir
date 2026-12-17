AI Incident Response — A unified incident picture and AI-driven investigation automation.

English | [Русский](README.md)

---

[Sb0rka IR website](https://ir.sb0rka.ru) | [Documentation](https://docs.sb0rka.com/en)

## Quick start

Requires [Task](https://taskfile.dev/).

```bash
# Start
task db:up
task db:migrate
task apps:up

# Check
curl http://localhost:8090/ping
curl http://localhost:8091/ping

# Logs
task apps:logs

# Stop
task apps:down
task db:down
```

## Standalone agent

`apps/agent/` is a terminal investigation agent on OpenCode that works without Sb0rka SOM. Fill `apps/agent/.env`, then run `task agent`. Setup, model settings and the manual check are in [apps/agent/README.md](apps/agent/README.md).

Contributing: [CONTRIBUTING.md](CONTRIBUTING.md). Agent rules: [AGENTS.md](AGENTS.md).
