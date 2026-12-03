#!/usr/bin/env bash
# Deploys (first time) or refreshes (afterwards) every service in one Juju
# model, using the artifacts in dist/.
#
# Usage: infra/deploy.sh <model> [--after <model>]
#   --after <model>  Promotion guard: refuse unless every service is already
#                    active in that model at exactly the version in dist/.
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/env.sh
source dist/manifest.env

model=${1:?usage: infra/deploy.sh <model> [--after <model>]}
after=
if [ "${2:-}" = --after ]; then
  after=${3:?--after needs a model name}
fi

for svc in $SERVICES; do
  if [ ! -f "dist/$svc.charm" ]; then
    echo "dist/$svc.charm is missing: run make pack" >&2
    exit 1
  fi
done

if [ -n "$after" ]; then
  status=$(juju status -m "$after" --format json)
  for svc in $SERVICES; do
    got=$(jq -r --arg a "$svc" \
      '.applications[$a] | "\(.["charm-version"] // "none") \(.["application-status"].current // "absent")"' \
      <<<"$status")
    if [ "$got" != "$CHARM_VERSION active" ]; then
      echo "Not promoting: $svc in $after is '$got', want '$CHARM_VERSION active'." >&2
      exit 1
    fi
  done
fi

status=$(juju status -m "$model" --format json)
for svc in $SERVICES; do
  image=$REGISTRY/$svc:$IMAGE_TAG
  if jq -e --arg a "$svc" '.applications[$a] != null' <<<"$status" >/dev/null; then
    echo "==> refresh $svc in $model ($CHARM_VERSION, $image)"
    juju refresh -m "$model" "$svc" --path "dist/$svc.charm" --resource "app-image=$image"
  else
    echo "==> deploy $svc to $model ($CHARM_VERSION, $image)"
    juju deploy -m "$model" "./dist/$svc.charm" "$svc" --resource "app-image=$image"
  fi
done
