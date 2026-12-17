FROM node:22-bookworm-slim

ARG OPENCODE_VERSION=1.19.5

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl python3 python-is-python3 \
    && rm -rf /var/lib/apt/lists/* \
    && npm install -g --no-audit --no-fund "opencode-ai@${OPENCODE_VERSION}" \
    && npm cache clean --force \
    && useradd --create-home --uid 10001 --shell /bin/bash app \
    && mkdir -p /opt/ir-agent /home/app/.config/opencode /home/app/.local /workspace \
    && chown -R app:app /home/app /workspace

COPY --chown=app:app config/prompt.md config/tui.jsonc /home/app/.config/opencode/
COPY entrypoint.sh write-models.mjs config/opencode.jsonc /opt/ir-agent/

WORKDIR /workspace
ENV HOME=/home/app
ENTRYPOINT ["/bin/sh", "/opt/ir-agent/entrypoint.sh"]
