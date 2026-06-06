# Go toolchain (build + run the agent's translation and the native Go behavioral
# suite) plus python3 (only to run the verifier's log parser / scorer; the tests
# themselves are Go). The tomli source is vendored under source_code/ and copied
# to /source, so the image builds hermetically with no clone at build time.
FROM golang:1.23-bookworm

ENV DEBIAN_FRONTEND=noninteractive
ENV NVM_SYMLINK_CURRENT=true
ENV PATH="/root/.nvm/current/bin:/home/user/.nvm/current/bin:${PATH}"

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        build-essential \
        ca-certificates \
        git \
        jq \
        patch \
        pkg-config \
        python3 \
        python3-pytest \
    && rm -rf /var/lib/apt/lists/*

# --- source repository (vendored) ---------------------------------------
COPY source_code/ /source/

# --- MANDATORY: Sycamore zero-test policy + strip non-portable extras ----
RUN rm -rf /source/.git /source/.github /source/tests /source/test \
        /source/benchmark /source/docs /source/.cache /source/build /source/dist \
    && find /source -name "__pycache__" -type d -prune -exec rm -rf {} + \
    && find /source -name "*.pyc" -delete

# --- runtime user (uid 1000, named `user`) ------------------------------
RUN if ! id -u user >/dev/null 2>&1; then \
        existing_user="$(getent passwd 1000 | cut -d: -f1)"; \
        if [ -n "$existing_user" ]; then \
            usermod -l user "$existing_user"; \
            existing_group="$(getent group 1000 | cut -d: -f1)"; \
            if [ -n "$existing_group" ]; then groupmod -n user "$existing_group"; fi; \
        else \
            useradd -m -u 1000 -s /bin/bash user; \
        fi; \
    fi \
    && mkdir -p /target /logs/verifier /logs/artifacts \
    && chmod -R a+rX /source \
    && chown -R user:user /source /target /logs \
    && chmod -R a+rwX /source /target /logs

# --- Harbor agent-runtime entrypoint shim -------------------------------
RUN printf '%s\n' \
        '#!/bin/sh' \
        'for candidate in "$HOME"/.nvm/current/bin/opencode "$HOME"/.nvm/versions/node/*/bin/opencode /root/.nvm/current/bin/opencode /root/.nvm/versions/node/*/bin/opencode /home/user/.nvm/current/bin/opencode /home/user/.nvm/versions/node/*/bin/opencode; do' \
        '    if [ -x "$candidate" ]; then exec "$candidate" "$@"; fi' \
        'done' \
        'echo "opencode executable not found after Harbor agent setup" >&2' \
        'exit 127' \
    > /usr/local/bin/opencode \
    && chmod +x /usr/local/bin/opencode

# --- target workspace: empty, initialized as a git repo (for patch apply) -
USER user
WORKDIR /target
RUN git init /target \
    && git config --global safe.directory "*" \
    && git config --global init.defaultBranch main

USER root
