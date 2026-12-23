#!/usr/bin/env bash
#
# Remove the local tags of one image repository that nothing will run again:
#
#   prune-images.sh <repository> <sha>...
#
# Every tag of <repository> that is not one of the given SHAs is removed, then
# the layers no tag holds any more. deploy.sh passes both environments' live
# tags and both rollback targets -- the two share one Docker daemon, so a dev
# deploy must not take production's images -- and static.sh passes the bundle
# it just installed, since its rollback store is the extracted bundles on
# disk, not the images.
#
# Each deploy pulls a few hundred megabytes and nothing ever removed them: by
# 2026-12-23 the host held 89 of these images, 9 GB, and its root filesystem
# was 0.2 GB above the 10 GB the camera samples need free (samples.MinFree),
# below which every camera's uploads are refused.
#
# It never fails a deploy: whatever it cannot remove is said and left.

set -uo pipefail

repo=${1:?usage: prune-images.sh <repository> <sha>...}
shift
keep=" $* "

removed=0
while IFS= read -r tag; do
  [ -n "$tag" ] || continue
  case "$keep" in *" $tag "*) continue ;; esac
  if docker rmi "${repo}:${tag}" >/dev/null 2>&1; then
    removed=$((removed + 1))
  else
    printf '\033[33m==>\033[0m could not remove %s:%s; left\n' "$repo" "$tag" >&2
  fi
done < <(docker images --format '{{.Tag}}' "$repo" 2>/dev/null | grep -v '^<none>$')

docker image prune -f >/dev/null 2>&1 || true
[ "$removed" -gt 0 ] && printf '\033[32m ok\033[0m removed %d old %s image(s)\n' "$removed" "$repo"
exit 0
