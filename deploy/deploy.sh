#!/usr/bin/env bash
#
# Deploy or roll back openipc.org.
#
#   ./deploy.sh prod <sha>     deploy that image to production
#   ./deploy.sh prod           deploy the last image built on master
#   ./deploy.sh dev <sha>      same, against dev.openipc.org
#   ./deploy.sh rollback prod  return to the last known-good image
#   ./deploy.sh status         what is running now
#
# Rollback is just a deploy of an older tag. The image is already in the local
# Docker cache, so it takes about as long as a container restart.
#
# What is deployed is the Go service (#287, #304): one image, two roles per
# environment. Migrations are NOT rolled back. Keep them additive -- never drop
# or rename a column in the same release that ships code depending on it -- or
# an image rollback will meet a schema it cannot read.

set -euo pipefail

GO_IMAGE="ghcr.io/openipc/website-go"
# readlink -f, not dirname $BASH_SOURCE: this script is normally invoked
# through the /usr/local/sbin/openipc-deploy symlink.
SELF="$(readlink -f "${BASH_SOURCE[0]}")"
COMPOSE_FILE="$(dirname "$SELF")/docker-compose.yml"
CHECKOUT_DIR="$(dirname "$SELF")"
# shellcheck source=deploy/env-checkout.sh
. "${CHECKOUT_DIR}/env-checkout.sh"
ENV_FILE="$(dirname "$COMPOSE_FILE")/.env"
STATE_DIR="/srv/www"
HEALTH_TIMEOUT=90

die() { printf '\033[31merror:\033[0m %s\n' "$*" >&2; exit 1; }
info() { printf '\033[36m==>\033[0m %s\n' "$*"; }
ok() { printf '\033[32m ok\033[0m %s\n' "$*"; }

compose() { docker compose --env-file "$ENV_FILE" -f "$COMPOSE_FILE" "$@"; }

# The checkout this script runs out of is what it reads docker-compose.yml and
# legacy-images from -- it is not a copy of the deploy, it is the deploy
# (#256). Defined first and then overridden by the real implementations, so an
# older checkout that does not carry that file still runs: the absence of a
# warning is the state being fixed, and it must not also be a crash.
checkout_warn() { :; }
checkout_report() { printf 'deploy checkout:\n  (deploy/checkout-status.sh is not in this checkout)\n'; }
# shellcheck source=checkout-status.sh
[ -r "${CHECKOUT_DIR}/checkout-status.sh" ] && . "${CHECKOUT_DIR}/checkout-status.sh"


# Every page this deploy serves carries the beacon tag (#181), and nginx
# proxies /api/a/count to 127.0.0.1:8081. If nothing is listening there the
# site is fine -- the counter is loaded with optional chaining and a dead
# upstream cannot break a page -- but it silently stops counting, and the
# dashboard shows a flat line that looks like an audience rather than an
# outage.
#
# That is exactly the state a rebuilt host is in: the image and the nginx
# configuration come back, the service does not, because installing it needs
# credentials and a download and is therefore deploy/install-analytics.sh
# rather than part of every deploy.
#
# So this does not install anything. It starts the unit if it is present and
# stopped, and says what to run if it is absent. It never fails the deploy:
# the site works without it, and refusing to ship a working site because its
# analytics are down would be the wrong trade.
check_analytics() {
  if ! systemctl list-unit-files openipc-analytics.service >/dev/null 2>&1 \
     || ! systemctl cat openipc-analytics >/dev/null 2>&1; then
    printf '\033[33m==> analytics not installed; pages will carry the beacon and nothing will count it\033[0m\n' >&2
    printf '    ANALYTICS_EMAIL=... ANALYTICS_PASSWORD=... %s/install-analytics.sh\n' "$(dirname "$SELF")" >&2
    return 0
  fi

  if ! systemctl is-active --quiet openipc-analytics; then
    printf '\033[33m==> analytics service is down, starting it\033[0m\n' >&2
    systemctl start openipc-analytics || true
  fi

  if systemctl is-active --quiet openipc-analytics; then
    ok "analytics is up ($(systemctl show openipc-analytics -p MemoryCurrent --value | awk '{printf "%.0fMB", $1/1048576}'))"
  else
    printf '\033[33m==> analytics service will not start; the beacon has no upstream\033[0m\n' >&2
    printf '    journalctl -u openipc-analytics -n 30\n' >&2
  fi
}

# Read a key from deploy/.env, empty if absent.
env_get() { [ -f "$ENV_FILE" ] && sed -n "s/^$1=//p" "$ENV_FILE" | tail -1 || true; }

env_set() {
  local key=$1 val=$2
  touch "$ENV_FILE"
  if grep -q "^${key}=" "$ENV_FILE"; then
    sed -i "s|^${key}=.*|${key}=${val}|" "$ENV_FILE"
  else
    printf '%s=%s\n' "$key" "$val" >> "$ENV_FILE"
  fi
}

warn() { printf '\033[33m==>\033[0m %s\n' "$*" >&2; }

#            web         firmware          ports      tag         rollback file  firmware cache                 release cache                          wall                    boards                    owner reports                     tools                     samples
target_for() {
  case "$1" in
    prod) echo "go-web-prod go-firmware-prod 3002 3003 GO_PROD_TAG .previous-prod /srv/www/shared/firmware     /srv/www/shared/go-release-cache     /srv/www/shared/wall     /srv/www/shared/boards     /srv/www/shared/owner-reports     /srv/www/shared/tools     /srv/www/shared/samples" ;;
    dev)  echo "go-web-dev  go-firmware-dev  3012 3013 GO_DEV_TAG  .previous-dev  /srv/www/shared/dev-firmware /srv/www/shared/dev-go-release-cache /srv/www/shared/dev-wall /srv/www/shared/dev-boards /srv/www/shared/dev-owner-reports /srv/www/shared/dev-tools /srv/www/shared/dev-samples" ;;
    *)    die "unknown target '$1' (expected prod or dev)" ;;
  esac
}

# The share role (camera sharing links): the same image and tag, no database,
# no volumes. Deployed and rolled back with the other two, and judged healthy
# on its own port.
#                 service        port
share_for() {
  case "$1" in
    prod) echo "go-share-prod 3004" ;;
    dev)  echo "go-share-dev  3014" ;;
  esac
}

# The image runs as uid 1000. A missing bind-mount source is created root-owned
# by Docker -- a rebuilt host, a restore -- and the container then fails every
# write with EACCES while still reporting healthy. Create each with the right
# ownership before anything mounts it, and refuse to deploy if it is there but
# wrong.
ensure_uid_1000_root() {
  local root=$1
  install -d -o 1000 -g 1000 -m 0755 "$root" \
    || die "cannot create ${root}"
  local owner
  owner=$(stat -c '%u:%g' "$root")
  [ "$owner" = "1000:1000" ] \
    || die "${root} is owned by ${owner}, expected 1000:1000 — the container runs as uid 1000 and would fail with EACCES"
}

# Four badges and logos other people embed, served by nginx from
# /srv/www/shared/images. That directory is host-only and in no backup, so
# without this a rebuilt host answers 404 for URLs published years ago on pages
# we do not control. Copied every deploy rather than once, so the repository
# stays the source of truth.
install_legacy_images() {
  # $SELF is resolved above precisely because this runs through the
  # /usr/local/sbin symlink; the images sit beside this script in the checkout.
  local src dest=/srv/www/shared/images
  src="$(dirname "$SELF")/legacy-images"
  [ -d "$src" ] || return 0

  install -d -o 1000 -g 1000 -m 0755 "$dest" || die "cannot create ${dest}"
  for f in "$src"/*; do
    case "$f" in *.md) continue ;; esac
    [ -f "$f" ] || continue
    install -o 1000 -g 1000 -m 0644 "$f" "$dest/" \
      || die "cannot install $(basename "$f") into ${dest}"
  done
}

# The monthly memo and the nightly jobs that feed it run from copies in
# /usr/local/sbin and /srv/www/shared, put there by install-metrics.sh, which
# nothing re-ran when they changed: October's memo met gk7205v500 as an unknown
# SoC from a segment table older than the catalogue. So each production deploy
# that comes up healthy installs them again from this checkout. Best effort:
# the site is already serving, and a metrics install that fails must say so,
# not fail the deploy. Production only -- dev's checkout is another branch.
install_metrics() {
  local installer out
  installer="$(dirname "$SELF")/install-metrics.sh"
  [ -x "$installer" ] || return 0
  if out=$("$installer" 2>&1); then
    ok "metrics tools installed from this checkout"
  else
    warn "install-metrics.sh failed; the memo and nightly reports run the previous copies:"
    printf '%s\n' "$out" | tail -5 >&2
  fi
}

wait_healthy() {
  local port=$1 deadline=$((SECONDS + HEALTH_TIMEOUT))
  info "waiting for http://127.0.0.1:${port}/up"
  while (( SECONDS < deadline )); do
    if curl -fsS --max-time 3 "http://127.0.0.1:${port}/up" >/dev/null 2>&1; then
      return 0
    fi
    sleep 2
  done
  return 1
}

# One deploy of an image repository at a time, from before it pulls to after
# it prunes (prune-images.sh): prod and dev share this Docker daemon, and a
# prune must not take an image the other has pulled and not yet recorded.
# Released when the script exits and fd 8 closes.
images_lock() {
  exec 8>"/var/lock/openipc-$1.lock"
  flock -w 900 8 || die "another deploy of $1 has held its lock for 15 minutes"
}

do_deploy() {
  # First, before any work -- checkout_test.go asserts that. The branch comes
  # off $1 rather than env_name below so it can stay first.
  checkout_warn "$CHECKOUT_DIR" "$(checkout_branch_for "${1:-prod}")"
  images_lock website-go
  local env_name=$1 sha=${2:-latest}
  local web fw web_port fw_port tag_key prev_file fw_cache rel_cache wall_root boards_root reports_root tools_root
  read -r web fw web_port fw_port tag_key prev_file fw_cache rel_cache wall_root boards_root reports_root tools_root samples_root <<<"$(target_for "$env_name")"
  local prev_path="${STATE_DIR}/${prev_file}"
  local share share_port
  read -r share share_port <<<"$(share_for "$env_name")"

  [ -f "/srv/www/.env.go-${env_name}" ] \
    || die "no /srv/www/.env.go-${env_name}: run deploy/install-go-service.sh first"

  ensure_uid_1000_root "$fw_cache"
  ensure_uid_1000_root "$rel_cache"
  # The Open Wall's variants. Absent, every upload is accepted and no image is
  # ever written.
  ensure_uid_1000_root "$wall_root"
  # The board catalogue's files, written by `openipc boards
  # import-openhisiipcam` inside the web container and served by nginx.
  ensure_uid_1000_root "$boards_root"
  # Owner reports' files (service/internal/reports), written once by the web
  # role. Not /srv/www/shared/reports: that is the analytics' directory, and
  # dev serves it to anyone with the staging password.
  ensure_uid_1000_root "$reports_root"
  # Samples cameras send to train their models on (service/internal/samples),
  # private: served only to maintainers through the web role.
  ensure_uid_1000_root "$samples_root"
  # ipctool's builds, pushed by its release job, served by nginx on port 80.
  ensure_uid_1000_root "$tools_root"
  install_legacy_images

  local previous
  previous=$(env_get "$tag_key")

  info "deploying ${GO_IMAGE}:${sha} to ${env_name}"
  docker pull "${GO_IMAGE}:${sha}" >/dev/null \
    || die "no such image tag '${sha}' — has the Actions build finished?"

  # Resolve floating tags (latest, a branch name) to the commit SHA the image
  # was actually built from, and record THAT. Recording 'latest' would make a
  # later rollback point at whatever latest has become by then rather than at
  # this build -- which is the opposite of what rollback is for.
  local resolved
  resolved=$(docker image inspect "${GO_IMAGE}:${sha}" \
    --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' 2>/dev/null || true)
  if [[ ! "$resolved" =~ ^[0-9a-f]{40}$ ]]; then
    die "image '${sha}' has no usable org.opencontainers.image.revision label (got '${resolved:-none}') — refusing to deploy something that cannot be rolled back to"
  fi
  if [ "$resolved" != "$sha" ]; then
    info "resolved ${sha} -> ${resolved:0:12}"
    # Tag it locally so Compose can address the immutable SHA without a re-pull.
    docker tag "${GO_IMAGE}:${sha}" "${GO_IMAGE}:${resolved}"
    sha=$resolved
  fi

  env_set "$tag_key" "$sha"

  info "migrating ${env_name}'s PostgreSQL"
  if ! compose run --rm --no-deps -T "$web" migrate; then
    [ -n "$previous" ] && env_set "$tag_key" "$previous"
    die "migration failed; tag left at ${previous:-unchanged}"
  fi

  info "starting ${web}, ${fw} and ${share}"
  compose up -d --no-deps "$web" "$fw" "$share"

  if wait_healthy "$web_port" && wait_healthy "$fw_port" && wait_healthy "$share_port"; then
    # Record what was running BEFORE this deploy, so `rollback` steps back one
    # release. Recording the current tag would make rollback a no-op.
    if [ -n "$previous" ] && [ "$previous" != "$sha" ]; then
      echo "$previous" > "$prev_path"
    fi
    ok "${env_name} is serving ${sha} on :${web_port}, :${fw_port} and :${share_port}"
    compose ps "$web" "$fw" "$share"
    prune_images
    # The NFS export of ipctool's builds follows production's image. It holds
    # no state and nothing depends on it, so it is started, not gated.
    if [ "$env_name" = prod ]; then
      compose up -d --no-deps go-nfs || warn "the NFS export (go-nfs) did not start"
      install_metrics
    fi
    check_analytics
  else
    printf '\033[31m==> health check failed; rolling back\033[0m\n' >&2
    echo "--- last 40 log lines ---" >&2
    compose logs --tail=40 "$web" "$fw" "$share" >&2 || true
    if [ -n "$previous" ]; then
      env_set "$tag_key" "$previous"
      compose up -d --no-deps "$web" "$fw" "$share"
      wait_healthy "$web_port" && wait_healthy "$fw_port" && wait_healthy "$share_port" \
        && printf '\033[33m==> rolled back to %s\033[0m\n' "$previous" >&2
    fi
    exit 1
  fi
}

# Every image either environment runs or would roll back to stays; any other
# tag of the service's image goes (deploy/prune-images.sh says why). Both
# environments, because they share this Docker daemon.
prune_images() {
  local keep=() f
  keep+=("$(env_get GO_PROD_TAG)" "$(env_get GO_DEV_TAG)")
  for f in "${STATE_DIR}/.previous-prod" "${STATE_DIR}/.previous-dev"; do
    [ -f "$f" ] && keep+=("$(cat "$f")")
  done
  [ -x "${CHECKOUT_DIR}/prune-images.sh" ] || return 0
  "${CHECKOUT_DIR}/prune-images.sh" "$GO_IMAGE" "${keep[@]}" || true
}

do_rollback() {
  local env_name=${1:-prod}
  local web fw web_port fw_port tag_key prev_file
  read -r web fw web_port fw_port tag_key prev_file _ <<<"$(target_for "$env_name")"
  local prev_path="${STATE_DIR}/${prev_file}"

  [ -f "$prev_path" ] || die "no previous image recorded for ${env_name} — pass a SHA explicitly"
  local previous current
  previous=$(cat "$prev_path")
  current=$(env_get "$tag_key")
  [ "$previous" != "$current" ] || die "${env_name} is already on ${previous}"
  info "rolling ${env_name} back from ${current:0:12} to ${previous:0:12}"
  do_deploy "$env_name" "$previous"
}

do_status() {
  # Both checkouts, because two of them is the thing most likely to surprise
  # somebody: production's rules come from deploy-src on master and dev's from
  # deploy-src-dev on dev, and a dev checkout left on last week's branch is a
  # dev site being judged by last week's rules.
  checkout_report "$DEPLOY_SRC_PROD" master
  if [ -d "$DEPLOY_SRC_DEV" ]; then
    printf '\n'
    checkout_report "$DEPLOY_SRC_DEV" dev
  else
    printf '\ndev checkout:\n  %s does not exist; dev runs production'"'"'s copy\n' \
      "$DEPLOY_SRC_DEV"
  fi
  printf '\nconfigured tags:\n'
  [ -f "$ENV_FILE" ] && sed 's/^/  /' "$ENV_FILE" || printf '  (no %s yet)\n' "$ENV_FILE"
  printf '\nrollback target (previous release):\n'
  for f in "${STATE_DIR}"/.previous-*; do
    [ -e "$f" ] && printf '  %s = %s\n' "$(basename "$f")" "$(cat "$f")"
  done
  printf '\ncontainers:\n'
  compose ps 2>/dev/null | sed 's/^/  /'
  printf '\nhealth:\n'
  for p in 3002 3003 3004 3012 3013 3014; do
    printf '  :%s ' "$p"
    curl -fsS --max-time 3 "http://127.0.0.1:${p}/up" >/dev/null 2>&1 && echo "ok" || echo "DOWN"
  done
}

case "${1:-}" in
  prod|dev)  do_deploy "$1" "${2:-}" ;;
  rollback)  do_rollback "${2:-prod}" ;;
  status)    do_status ;;
  *)         sed -n '3,17p' "$SELF" | sed 's/^# \{0,1\}//'; exit 1 ;;
esac
