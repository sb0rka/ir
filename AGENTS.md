# Правила разработки

## Источник правды

- OpenAPI редактируется в `api/<service>/openapi.yaml`, `paths/` и `shared/`.
- `packages/contract/**/*.gen.go` и `packages/contract-ts/**/*.d.ts` создаёт
  `task gen`; вручную их не менять.
- После изменения контракта запускать `task gen` и коммитить результат вместе
  со спекой.

## Границы кода

- `cmd/ir-api` связывает `server`, `transport` и `store/psql`; `server` зависит
  от `store.Database` и транспортных интерфейсов, а `transport` не импортирует
  `server`.
- HTTP-обработчики работают с SQL через `store.Database`.
- Общий код для `api`, `auth` и `ir-api` сначала проверять в
  `github.com/sb0rka/sb0rka/packages/core`. Не копировать конфиг, логирование,
  PostgreSQL-пул и auth context.
- `authentication` обслуживается HTTP transport: cookies и redirects не входят
  в business Server. Его generated ServerInterface входит в transport.API через
  композицию с DomainAPI; gen-stubs пропускает этот домен.
- Сгенерированный роутер регистрируется в `registerDomains`; один новый домен
  требует обновить также интерфейс `transport.API`.

## Безопасность

- `project_id` берётся только из проверенного `X-Project-ID`; любой запрос по
  идентификатору фильтруется по нему.
- Отсутствующая и чужая запись обе отвечают `404`.
- Внутри разрешённого проекта пользователи имеют одинаковые права IR. Пользовательский JWT имеет
  аудиторию `sb0rka-ir`; локальная сессия, отдельный consent и текущий RBAC API
  проверяются перед каждым project-scoped REST/MCP запросом. `X-Project-ID`
  выбирает проект, но не предоставляет доступ.
- Проектный ключ `s0_ir_agent_…` открывает доменные REST/MCP операции после
  проверки активного SHA-256 и проекта в БД IR на каждом запросе. Управление
  ключом, OIDC и конфигурацией остаётся пользовательским. Ротация сразу
  инвалидирует прежний ключ; исходное значение хранится в Platform Secrets.
- Агентская запись результатов и предложений групп не зависит от SoM issue.
  Автор аудита берётся из проверенного auth context, а не из входного JSON.
- Group decisions дополнительно ограничены корнем `parent_id` дерева:
  `(project_id, root_investigation_id)`. Независимые roots не разделяют группы,
  review, lineage или idempotency. Group scope не расширяет graph view и не
  является новым ACL. Инварианты и frontend API — в [docs/grouping.md](docs/grouping.md).
- Gateway определяет источники по серверной конфигурации backend и credentials
  проекта. Пользовательский путь проверяет grants/RBAC; агентский проверяет тот
  же Bearer в БД IR и читает локальную AES-GCM-копию конфигурации без Auth или
  Platform calls. Копия обновляется при сохранении/перечитывании через IR;
  `IR_GATEWAY_CONFIGURATION_KEY` общий для IR/Gateway и независим от session/OIDC
  ключей. Vendor URL и NAD store IDs остаются серверными параметрами. Индекс Wazuh
  и поле идентификатора документа задаются в JSON проекта (`index`,
  `document_id_field`), а не переменными процесса. Список индексов доступен
  пользовательской сессии и не отдаётся агентскому ключу.

## Проверки

```bash
task spec
task check
```

Для новой логики добавлять тесты. Минимум для transport/store — успешный путь,
невалидный ввод и чужой проект.

## Документация

README и AGENTS содержат только актуальные правила первого уровня. Подробные
решения размещаются рядом с кодом или в `docs/`. Комментарий объясняет причину
или инвариант, а не пересказывает имя функции.

<!-- gitnexus:start -->
# GitNexus — Code Intelligence

This project is indexed by GitNexus as **ir** (16563 symbols, 45604 relationships, 236 execution flows).

> Index stale? Run `node .gitnexus/run.cjs analyze --index-only` from the project root — it auto-selects an available runner. No `.gitnexus/run.cjs` yet? Bootstrap with `npx`, `bunx`, or `pnpm dlx` — e.g. `bunx gitnexus@latest analyze` (npm 11 npx crash; #1939).

## Always Do

- **MUST run impact before editing.** Use `impact({target: "symbolName", direction: "upstream"})` or `node .gitnexus/run.cjs impact "symbolName" --direction upstream --repo .`; report callers, processes, and risk. Never substitute grep for graph analysis.
- **MUST analyze graph changes before committing.** Use `detect_changes({scope: "all"})` (MCP) or `node .gitnexus/run.cjs detect-changes --scope all --repo .` (CLI fallback). `partial: true` or `truncated: true` is not a clean check — a zero means unseen, not unaffected; re-run it. For regression review: `detect_changes({scope: "compare", base_ref: "main"})` or `node .gitnexus/run.cjs detect-changes --scope compare --base-ref "main" --repo .`.
- MUST warn on HIGH/CRITICAL `risk` pre-edit; never use `riskSharedAxes` to waive a HIGH/CRITICAL `risk` warning. Compare File/symbol: MCP File omits axes; Graph-RAG expands File.
- **MUST treat `risk: UNKNOWN` as unresolved, not as low.** An empty caller set is not evidence the symbol is unused — it can also mean the callers are not resolvable by the index (plain-object property access, dynamic dispatch, cross-language calls). `impact` pairs `UNKNOWN` with a `riskNote` saying so. Confirm with a text search before treating the symbol as safe to change or delete; do not proceed on the strength of a zero.
- **MUST use `query({search_query: "concept"})` for concepts/flows, `context({name: "symbolName"})` for a named symbol, or `impact` for blast radius, on read-only callers, dependencies, imports, or execution flow.** Graph first; text search only for empty/`UNKNOWN`/literals.
- For security review, `explain({target: "fileOrSymbol"})` lists taint findings (source→sink flows; needs `analyze --pdg`).

## Never Do

- NEVER edit a function, class, or method before MCP/CLI impact analysis.
- NEVER ignore HIGH or CRITICAL risk warnings from impact analysis, and never read `UNKNOWN` as an all-clear — it means the walk could not answer, which is the one verdict that requires confirming by other means.
- NEVER rename symbols with find-and-replace — use `rename` which understands the call graph.
- NEVER commit before MCP/CLI graph change analysis.

## Resources

| Resource | Use for |
| --- | --- |
| `gitnexus://repo/ir/context` | Codebase overview, check index freshness |
| `gitnexus://repo/ir/clusters` | All functional areas |
| `gitnexus://repo/ir/processes` | All execution flows |
| `gitnexus://repo/ir/process/{name}` | Step-by-step execution trace |

## CLI

| Task | Read this skill file |
| --- | --- |
| Understand architecture / "How does X work?" | `.claude/skills/gitnexus-exploring/SKILL.md` |
| Blast radius / "What breaks if I change X?" | `.claude/skills/gitnexus-impact-analysis/SKILL.md` |
| Trace bugs / "Why is X failing?" | `.claude/skills/gitnexus-debugging/SKILL.md` |
| Rename / extract / split / refactor | `.claude/skills/gitnexus-refactoring/SKILL.md` |
| Tools, resources, schema reference | `.claude/skills/gitnexus-guide/SKILL.md` |
| Index, status, clean, wiki CLI commands | `.claude/skills/gitnexus-cli/SKILL.md` |

<!-- gitnexus:end -->
