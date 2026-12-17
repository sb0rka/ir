#!/bin/sh
# Writes the gateway model catalog into the OpenCode config, then hands the process over to OpenCode.
# Starts as root only to give the shared workspace and the agent home to AGENT_UID.
set -e
if [ "$(id -u)" -eq 0 ]; then
  uid=${AGENT_UID:-10001}
  gid=${AGENT_GID:-10001}
  mkdir -p /workspace /home/app/.local /home/app/.config/opencode
  chown "$uid:$gid" /home/app
  chown -R "$uid:$gid" /home/app/.config
  for dir in /workspace /home/app/.local; do
    owner=$(stat -c %u:%g "$dir")
    if [ "$owner" != "$uid:$gid" ]; then
      chown -R "$uid:$gid" "$dir"
    fi
  done
  exec setpriv --reuid "$uid" --regid "$gid" --clear-groups --inh-caps=-all /bin/sh "$0" "$@"
fi
node "$(dirname "$0")/write-models.mjs"
exec opencode "$@"
