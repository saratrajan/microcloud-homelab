#!/usr/bin/env bash
# Packs rocks and charms into dist/ and records which commit they came from.
# Usage: infra/build.sh [rocks|charms|all]
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/env.sh

what=${1:-all}

if [ -n "$(git status --porcelain)" ] && [ "${ALLOW_DIRTY:-}" != 1 ]; then
  echo "Uncommitted changes. Commit first: the image tag and the charm version" >&2
  echo "are taken from HEAD. Set ALLOW_DIRTY=1 to build anyway." >&2
  exit 1
fi

sha=$(git rev-parse --short HEAD)
commit_ts=$(git log -1 --format=%ct)
charm_version="$sha-$commit_ts"
mkdir -p dist

for svc in $SERVICES; do
  dir=services/$svc

  if [ "$what" != charms ]; then
    echo "==> rock $svc"
    rm -f "$dir"/*.rock
    (cd "$dir" && rockcraft pack)
    cp "$dir"/*.rock "dist/$svc.rock"
  fi

  if [ "$what" != rocks ]; then
    if [ ! -f "$dir/charm/charmcraft.yaml" ]; then
      echo "$dir/charm/charmcraft.yaml is missing: run charmcraft init first (runbook, phase E)" >&2
      exit 1
    fi
    echo "==> charm $svc (version $charm_version)"
    # Juju reports the first line of this file as charm-version. The DORA
    # exporter reads the commit time back out of it to compute lead time.
    echo "$charm_version" > "$dir/charm/version"
    rm -f "$dir"/charm/*.charm
    (cd "$dir/charm" && charmcraft pack)
    cp "$dir"/charm/*.charm "dist/$svc.charm"
  fi
done

cat > dist/manifest.env <<EOF
IMAGE_TAG=$sha
CHARM_VERSION=$charm_version
EOF
echo "dist/ now holds commit $sha (charm version $charm_version)"
