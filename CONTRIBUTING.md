# Contributing Guidelines

Thank you for your interest in contributing to Sb0rka IR!

## Repository layout

- `api/`: OpenAPI contracts by service
- `apps/dashboard/`: React app for displaying investigation data
- `apps/gateway/`: Go gateway for external security tools
- `apps/investigations/`: Go API service
- `db/migrations/`: database schema and SQL migrations
- `packages/contract/`: generated Go contract
- `packages/contract-ts/`: generated TypeScript contract
- `packages/common/`: shared functional modules

## API source of truth

- Edit OpenAPI in `api/<service>/openapi.yaml`, `paths/`, and `shared/`.
- Produce the Go and TypeScript contracts with `task gen`. Do not edit generated files by hand.
- After a spec change, run `task gen` and commit the generated output together with the spec.

## Code boundaries

- For shared API code, check `github.com/sb0rka/sb0rka/packages/core` before copying an existing solution.
- The Sb0rka auth app handles authentication. IR acts as an OIDC client.
- Take `project_id` only from a verified `X-Project-ID`, and filter every lookup by it.
- A required `X-Project-ID` selects an authorized project. Store `project_id` on shared project entities and hypotheses, and enforce it with composite foreign keys.
- RBAC, key rotation, and key storage stay on the Sb0rka side.
- Agent writes of results and suggestions do not depend on a SoM issue.
- Group decisions stay within one tree root, `(project_id, root_investigation_id)`, taken from `parent_id`. Separate roots do not share groups, review, lineage, or idempotency. Group scope does not widen the graph view and is not a new ACL.
- The UI looks up data through Gateway REST. The agent uses read-only `gateway_*` tools on the same MCP server.
- The investigations API is not a data lake. It does not store the full stream or vendor raw payloads.
