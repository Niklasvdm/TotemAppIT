#!/usr/bin/env bash
# =============================================================================
# upgrade-prod.sh: keep a PROD host's OS current (prod runs only the shipped
# binary, so there is no toolchain or source to update, unlike update.sh).
#
# Steps:
#   1. backup      consistent DB snapshot via backup.sh --stop (workstation mode)
#   2. keyrings    make /etc/apt/keyrings/*.gpg world-readable (apt verifies
#                  signatures as the unprivileged _apt user; a 0600 keyring
#                  makes `apt-get update` fail with "repository is not signed")
#   3. apt         update + upgrade + autoremove (non-interactive)
#   4. verify      totemd active + /healthz, and report whether a reboot is due
#
#   From your workstation (runs over SSH on the host):
#     ./deploy/upgrade-prod.sh root@192.168.10.200
#     ./deploy/upgrade-prod.sh root@192.168.10.200 --restart    # also restart totemd
#     ./deploy/upgrade-prod.sh root@192.168.10.200 --no-backup  # skip step 1
#   On the host itself (no backup step; run backup.sh yourself first):
#     ./deploy/upgrade-prod.sh [--restart]
#
# The binary is static Go, so apt upgrades never change what totemd runs and a
# restart is not needed by default. New code ships with deploy.sh, not this.
# =============================================================================
set -euo pipefail

# Workstation mode: back up first (unless --no-backup), then re-run on the host.
if [ "${1:-}" ] && [[ "$1" == *@* ]]; then
  REMOTE_HOST="$1"; shift
  args=()
  backup=1
  for a in "$@"; do
    case "$a" in
      --no-backup) backup=0 ;;
      *) args+=("$a") ;;
    esac
  done
  if [ "$backup" = 1 ]; then
    echo "==> backup"
    "$(cd "$(dirname "$0")" && pwd)/backup.sh" "$REMOTE_HOST" --stop
  fi
  exec ssh -o BatchMode=yes "$REMOTE_HOST" "bash -s -- ${args[*]:-}" < "$0"
fi

RESTART=0
for a in "$@"; do
  case "$a" in
    --restart) RESTART=1 ;;
    --no-backup) ;;   # only meaningful in workstation mode
    *) echo "unknown option: $a" >&2; exit 1 ;;
  esac
done

SUDO=""
if [ "$(id -u)" != 0 ]; then
  command -v sudo >/dev/null || { echo "need root (or sudo)" >&2; exit 1; }
  SUDO="sudo"
fi

echo "==> apt keyrings"
shopt -s nullglob
for k in /etc/apt/keyrings/*.gpg /etc/apt/keyrings/*.asc; do
  if [ "$(stat -c %a "$k")" != 644 ]; then
    echo "   $k: $(stat -c %a "$k") -> 644 (public key, _apt must read it)"
    $SUDO chmod 644 "$k"
  fi
done
shopt -u nullglob

echo "==> OS packages (apt)"
$SUDO apt-get update -q
# `env` carries DEBIAN_FRONTEND whether or not $SUDO is set.
$SUDO env DEBIAN_FRONTEND=noninteractive apt-get -y -q \
  -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold upgrade
$SUDO env DEBIAN_FRONTEND=noninteractive apt-get -y -q autoremove --purge

if [ "$RESTART" = 1 ]; then
  echo "==> restarting totemd"
  $SUDO systemctl restart totemd
  sleep 2
fi

echo "==> verify"
status=0
if systemctl is-active --quiet totemd; then
  echo "   totemd: active"
else
  echo "   totemd: NOT active (journalctl -u totemd -n 50)" >&2
  status=1
fi
if curl -fsS http://127.0.0.1:8683/healthz >/dev/null 2>&1; then
  echo "   /healthz: ok"
else
  echo "   /healthz: FAILED" >&2
  status=1
fi
if [ -f /var/run/reboot-required ]; then
  echo "   reboot required ($(tr '\n' ' ' < /var/run/reboot-required.pkgs 2>/dev/null))"
else
  echo "   no reboot needed"
fi

[ "$status" = 0 ] && echo "done." || { echo "upgrade finished with problems" >&2; exit 1; }
