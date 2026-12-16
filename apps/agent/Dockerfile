FROM node:22-bookworm-slim

ARG OPENCODE_VERSION=1.19.5

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates ripgrep \
    && rm -rf /var/lib/apt/lists/* \
    && npm install -g "opencode-ai@${OPENCODE_VERSION}" \
    && npm cache clean --force \
    && useradd --create-home --uid 10001 --shell /bin/bash app

COPY config/ /home/app/.config/opencode/

RUN mkdir -p /home/app/.local /workspace \
    && chown -R app:app /home/app /workspace

USER app
WORKDIR /workspace

ENV HOME=/home/app \
    LLM_CONTEXT_TOKENS=128000 \
    LLM_OUTPUT_TOKENS=8192

ENTRYPOINT ["opencode"]
