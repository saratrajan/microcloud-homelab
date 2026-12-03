# Runbook

Every command, in order, with how to check it worked. Phases are added as they are built.

## Host

| Item | Value |
|---|---|
| Host | One Ubuntu 26.10 desktop: 20 cores, 30 GB RAM, KVM available |
| LXD storage | ZFS on a dedicated USB disk (`USB_DISK_ID`, about 100 GB, USB 2.0). It is wiped in phase B. |
| Network | One NIC (`HOST_NIC`) with a DHCP address (`HOST_IP_CIDR`). MicroCloud binds to this address, so reserve it on the router or the LXD cluster breaks when it changes. |
| Root | Root steps are scripts in `infra/` that you run yourself with `sudo`. |

### Host-specific values

Addresses, interface names and disk serials stay out of git. They live in `infra/local.env`, which is gitignored.

```bash
cp infra/local.env.example infra/local.env
ip -br a                                  # pick HOST_NIC and HOST_IP_CIDR
ls -l /dev/disk/by-id/ | grep usb         # pick USB_DISK_ID (the whole disk, not a -partN entry)
$EDITOR infra/local.env
```

Verify: `git status --short` does not list `infra/local.env`, and `git check-ignore infra/local.env` prints the path.

Never commit Juju client data (`~/.local/share/juju`), a kubeconfig, Terraform state, or any password. Where a step needs a secret, this runbook shows the command that fetches it, not the value.

## Conventions (checked against the docs on 2026-12-03)

- The Go 12-factor charm (`go-framework`, Ubuntu 24.04 track, paas-charm 1.x) injects `APP_PORT` (default 8080), `APP_METRICS_PORT` (default 8080) and `APP_METRICS_PATH` (default `/metrics`). The app must serve metrics itself.
- There is no health-check convention. `/healthz` is the app's own endpoint.
- `rockcraft.yaml` must sit next to `go.mod`, and the rock name must equal the last element of the module path. That is why each rock and charm lives under `services/<name>/` instead of top-level `rocks/` and `charms/`.

## Phase A: Go services

### Prerequisites

Go 1.26 or newer (the Prometheus client requires it; the `go` snap is 1.27).

```bash
sudo snap install go --classic
go version                      # expect go1.26 or newer
```

No Go on the machine? Any `make` target accepts a different toolchain through `GO=`, for example a wrapper script that runs `docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -e CGO_ENABLED=0 -v "$PWD":"$PWD" -w "$PWD" golang:1.27-alpine go "$@"`.

### Test and build

```bash
make test
make build
```

Verify:

- `make test` prints `ok` for both `travel-flights` and `travel-hotels`.
- `ls bin/` shows `travel-flights` and `travel-hotels`.

### Run locally

```bash
make run-flights                # terminal 1, listens on :8081
make run-hotels                 # terminal 2, listens on :8082
```

Verify from a third terminal:

```bash
curl -s localhost:8081/healthz                             # {"service":"travel-flights","status":"ok"}
curl -s localhost:8081/flights | jq .count                 # 6
curl -s 'localhost:8081/flights?origin=yvr&destination=lhr' | jq -r '.flights[].id'   # FL-1001
curl -s localhost:8081/flights/FL-1004 | jq -r .destination # DEL
curl -s -o /dev/null -w '%{http_code}\n' localhost:8081/flights/nope                  # 404

curl -s localhost:8082/healthz                             # {"service":"travel-hotels","status":"ok"}
curl -s 'localhost:8082/hotels?city=vancouver' | jq .count # 2
curl -s localhost:8082/hotels/HT-2006 | jq -r .city        # Paris

curl -s localhost:8081/metrics | grep -E '^(http_requests_total|travel_build_info|go_goroutines)'
```

The last command must show `http_requests_total` series labelled by `route`, `method` and `code`, one `travel_build_info` line, and `go_goroutines`.

### Metrics on a separate port

This is what happens in the charm when `metrics-port` differs from `app-port`.

```bash
APP_PORT=8082 APP_METRICS_PORT=9082 ./bin/travel-hotels
curl -s -o /dev/null -w '%{http_code}\n' localhost:8082/metrics   # 404
curl -s localhost:9082/metrics | grep travel_build_info           # one line
```

### Endpoints

| Service | Endpoint | Notes |
|---|---|---|
| travel-flights | `GET /flights` | Optional `origin` and `destination` filters, case-insensitive |
| travel-flights | `GET /flights/{id}` | 404 with a JSON error for an unknown id |
| travel-hotels | `GET /hotels` | Optional `city` filter, case-insensitive |
| travel-hotels | `GET /hotels/{id}` | 404 with a JSON error for an unknown id |
| both | `GET /healthz` | Always 200 while the process is up |
| both | `GET /metrics` | Path and port follow `APP_METRICS_PATH` and `APP_METRICS_PORT` |
