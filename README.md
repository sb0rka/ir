AI Incident Response — Единая картина инцидента и AI-автоматизация расследований.

Русский | [English](README_EN.md)

---

[Сайт Sb0rka IR](https://ir.sb0rka.ru) | [Документация](https://docs.sb0rka.com/ru)

## Быстрый старт

Требуется [Task](https://taskfile.dev/).

```bash
# Запуск
task db:up
task db:migrate
task apps:up

# Проверка
curl http://localhost:8090/ping
curl http://localhost:8091/ping

# Логи
task apps:logs

# Остановка
task apps:down
task db:down
```

## Автономный агент

`apps/agent/` — агент расследований на OpenCode с чатом в командной строке, работает без Sb0rka SOM. Заполните `apps/agent/.env` и выполните `task agent`. Настройка, параметры модели и ручная проверка описаны в [apps/agent/README.md](apps/agent/README.md).

Совместная разработка: [CONTRIBUTING.md](CONTRIBUTING.md). Правила для агентов: [AGENTS.md](AGENTS.md).
