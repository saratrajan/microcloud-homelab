# microcloud-homelab

A learning sandbox for the Canonical stack, end to end, on one machine: MicroCloud, LXD, Canonical Kubernetes, Juju, rocks, charms, COS Lite and DORA metrics. There is no redundancy by design: a reboot interrupts every service until the host is back. Nothing is lost, and the runbook lists the few things to restart by hand.

![Single-node learning version: one Ubuntu host running a single-member MicroCloud, with one LXD VM for Canonical Kubernetes holding the travel-lab, travel-prod and cos Juju models](docs/images/single-node-learning-version.png)

## What gets built

- **Two Go services**, `travel-flights` and `travel-hotels`: small read-only REST APIs with `/healthz` and Prometheus metrics.
- **One rock and one charm per service**, using the Go 12-factor (`go-framework`) profile of Rockcraft and Charmcraft.
- **A single-member MicroCloud** (LXD only) with ZFS on a dedicated disk and a NAT bridge.
- **One LXD VM** running the Canonical Kubernetes `k8s` snap.
- **A Juju controller** in an LXD container, with the cluster added as a second cloud and three models: `travel-lab`, `travel-prod` and `cos`.
- **A lab-to-prod flow**: deploy to `travel-lab`, then promote the same charm files and image to `travel-prod`.
- **COS Lite** in the `cos` model, related to both travel models for metrics, logs and dashboards.
- **A DORA exporter** that polls Juju and exposes deployment frequency, lead time, change failure rate and time to restore, with a Grafana dashboard that switches between lab and prod.

## Start here

[docs/runbook.md](docs/runbook.md) has every command in order, each with a way to check it worked.

| Phase | What it covers |
|---|---|
| A | Go services and tests, running locally |
| B | Snaps, MicroCloud, ZFS, NAT bridge, registry, Kubernetes VM |
| C | Juju controller, Kubernetes cloud, models |
| D | Rocks built and pushed to the local registry |
| E | Charms deployed to `travel-lab`, then promoted to `travel-prod` |
| F | COS Lite, cross-model relations, Traefik |
| G | DORA exporter and dashboard |

Status: phase A has been run and verified. Phases B to G are written from the current docs and are being run for the first time; the runbook marks the steps that are not yet proven.

## Layout

```
services/travel-flights/    Go module, rockcraft.yaml, charm/ (generated in phase E)
services/travel-hotels/     same
dora-exporter/              Go exporter that derives DORA metrics from juju status
dashboards/                 Grafana dashboard JSON, loaded through COS
infra/                      lab settings, build and deploy scripts, COS Terraform
docs/runbook.md             the setup guide
Makefile                    build, test, pack, push, deploy-lab, promote-prod
```

## Requirements

One Ubuntu machine with hardware virtualisation, 16 GB of RAM or more, and a spare disk of about 100 GB that can be wiped. Host-specific values (addresses, interface names, disk ids) go in `infra/local.env`, which is not committed; see `infra/local.env.example`.
