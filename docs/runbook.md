# Runbook

Every command, in order, with how to check it worked. Run one numbered step at a time and check the "Verify" lines before moving on.

**Status:** phase A has been run and verified. Phases B to G were written from the current docs on 2026-12-03 and have not been run on this host yet. Steps that rest on an inference rather than a documented command are marked *(unverified)*; the Troubleshooting section at the end lists the fallback for each.

Rough time on a USB 2.0 disk: B 30 min, C 10 min, D 15 min, E 30 min, F 30 min, G 15 min. Most of it is downloads and builds.

## Design

![Single-node learning version: one Ubuntu host running a single-member MicroCloud, with one LXD VM for Canonical Kubernetes holding the travel-lab, travel-prod and cos Juju models](images/single-node-learning-version.png)

Where this runbook differs from the diagram:

- **Host:** the diagram says Ubuntu 24.04 with about 16 GB of RAM. This build runs on Ubuntu 26.10 with 30 GB, which is why it uses MicroCloud 3 and LXD 6.
- **Traefik:** the diagram shows Traefik only in the `cos` model. Here each travel model also gets its own Traefik for ingress to the services (phase F3).
- **Order:** the diagram's steps deploy COS Lite before the two charms. Here the charms go first (phase E) and COS Lite follows (phase F), so each phase can be verified on its own.
- **Not drawn:** the registry and the DORA exporter both run on the host, next to LXD, not inside Kubernetes.

## Host

| Item | Value |
|---|---|
| Host | One Ubuntu 26.10 desktop: 20 cores, 30 GB RAM, KVM available |
| LXD storage | ZFS on a dedicated USB disk (`USB_DISK_ID`, about 100 GB, USB 2.0). It is wiped in phase B. |
| Network | One NIC (`HOST_NIC`) with a DHCP address (`HOST_IP_CIDR`). MicroCloud binds to this address, so reserve it on the router or the LXD cluster breaks when it changes. |
| Root | Root steps use `sudo` and are run by hand. |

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

### Lab layout

These values are in `infra/env.sh`. Change them there, not in the commands.

| Thing | Value |
|---|---|
| LXD bridge with NAT | `lxdbr0`, host is `10.10.10.1/24`, DHCP `10.10.10.50` to `.150` |
| Kubernetes VM | `k8s`, fixed address `10.10.10.10`, 4 CPU, 12 GiB RAM, 60 GiB disk |
| Load balancer pool | `10.10.10.200` to `.220` (one address per Traefik) |
| Registry | `10.10.10.1:5000` on the host (also `localhost:5000`) |
| Juju controller | `lxd-ctl`, in an LXD container |
| Kubernetes cloud in Juju | `ck8s`, with models `travel-lab`, `travel-prod`, `cos` |
| DORA exporter | on the host, `10.10.10.1:9099` |

### Every new terminal

```bash
cd <repo root>
source infra/env.sh
```

Verify: `echo "$HOST_NIC $HOST_IP_CIDR $USB_DISK_ID $VM_IP"` prints four values.

## Conventions (checked against the docs on 2026-12-03)

- The Go 12-factor charm (`go-framework`, Ubuntu 24.04 track, paas-charm 1.x) injects `APP_PORT` (default 8080), `APP_METRICS_PORT` (default 8080) and `APP_METRICS_PATH` (default `/metrics`). The app must serve metrics itself.
- There is no health-check convention. `/healthz` is the app's own endpoint.
- `rockcraft.yaml` must sit next to `go.mod`, and the rock name must equal the last element of the module path. That is why each rock and charm lives under `services/<name>/` instead of top-level `rocks/` and `charms/`.
- Local charm revision numbers are per model and go up on every upload, so "revision 3" in lab and "revision 3" in prod are unrelated. Identity is the git commit, stamped into the charm's `version` file as `<short sha>-<commit unix time>` and shown by Juju as `charm-version`.
- Juju has no event stream for charm changes (the watcher API is gone in Juju 4), so the DORA exporter polls `juju status`.

## Phase A: Go services

### A1. Prerequisites

Go 1.26 or newer (the Prometheus client requires it; the `go` snap is 1.27).

```bash
sudo snap install go --classic
go version                      # expect go1.26 or newer
```

### A2. Test and build

```bash
make test
make build
```

Verify:

- `make test` prints `ok` for `travel-flights`, `travel-hotels` and `dora-exporter`.
- `ls bin/` shows `travel-flights`, `travel-hotels` and `dora-exporter`.

### A3. Run locally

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

### A4. Metrics on a separate port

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

## Phase B: host, MicroCloud, storage, network, Kubernetes VM

### B1. Install the snaps

Ubuntu 26.10 is newer than anything in the MicroCloud support matrix. The matrix pairs MicroCloud 3 with LXD 6 for 26.04, so those are the channels used here.

```bash
sudo snap install lxd --channel=6/stable
sudo snap install microcloud --channel=3/stable
sudo snap install juju --channel=3/stable
sudo snap install rockcraft --classic
sudo snap install charmcraft --classic
sudo snap install go --classic
sudo snap install terraform --classic
sudo snap refresh --hold lxd microcloud      # no surprise upgrade in the middle of the lab
```

Verify:

```bash
snap list lxd microcloud juju rockcraft charmcraft go terraform
id -nG | tr ' ' '\n' | grep -x lxd           # prints lxd
```

If the second command prints nothing: `sudo usermod -aG lxd "$USER"`, then log out and in again.

### B2. Wipe the USB disk

**This destroys everything on the disk.** Look before you wipe.

```bash
lsblk -o NAME,SIZE,TRAN,MODEL,SERIAL,FSTYPE,MOUNTPOINTS "$USB_DISK_ID"
```

Stop unless the output shows exactly one disk, with `TRAN` `usb`, and the size, model and serial you expect. If anything is off, fix `USB_DISK_ID` in `infra/local.env` first.

```bash
sudo umount "$USB_DISK_ID"-part* 2>/dev/null || true
sudo wipefs --all $(lsblk -nrpo NAME "$USB_DISK_ID" | tac)   # partitions first, then the disk
sudo blockdev --rereadpt "$USB_DISK_ID"
```

Verify: `lsblk -o NAME,SIZE,FSTYPE,MOUNTPOINTS "$USB_DISK_ID"` shows one line, no partitions, empty `FSTYPE`.

### B3. Initialise a single-member MicroCloud

LXD only: MicroCeph and MicroOVN are not installed, so MicroCloud configures neither. The preseed below is assembled from the documented keys *(unverified: the docs have no single-member example)*.

```bash
LOOKUP_SUBNET=$(python3 -c "import ipaddress,os; print(ipaddress.ip_interface(os.environ['HOST_IP_CIDR']).network)")
echo "$LOOKUP_SUBNET"            # the LAN subnet, for example 192.0.2.0/24

sudo microcloud preseed <<EOF
lookup_subnet: ${LOOKUP_SUBNET}
initiator: $(hostname)
session_passphrase: $(openssl rand -hex 16)
systems:
- name: $(hostname)
  storage:
    local:
      path: ${USB_DISK_ID}
      wipe: true
EOF
```

Verify:

```bash
lxc cluster list                 # one member, your hostname, ONLINE
lxc storage list                 # pool "local", driver zfs, state CREATED
lxc storage info local           # total space close to the size of the USB disk
lxc network list                 # may show lxdfan0: MicroCloud falls back to the Ubuntu Fan without OVN
```

### B4. Make ZFS bearable on USB 2.0 flash (optional, recommended)

`sync=disabled` turns every `fsync` into a no-op. A power cut can lose the last few seconds of writes, which is acceptable here and nowhere else.

```bash
sudo apt-get install -y zfsutils-linux
sudo zfs set sync=disabled local
```

Verify: `zfs get -H -o value sync local` prints `disabled`.

### B5. Create the NAT bridge and make it the default network

On a clustered LXD a network is created in two steps: once per member, then for the cluster.

```bash
lxc network create "$LAB_BRIDGE" --target "$(hostname)"
lxc network create "$LAB_BRIDGE" ipv4.address="$BRIDGE_CIDR" ipv4.nat=true \
  ipv4.dhcp.ranges="$DHCP_RANGE" ipv6.address=none

lxc profile device remove default eth0 2>/dev/null || true    # drops the fan NIC if there is one
lxc profile device add default eth0 nic network="$LAB_BRIDGE" name=eth0
```

Verify:

```bash
ip -br addr show "$LAB_BRIDGE"   # 10.10.10.1/24
lxc network show "$LAB_BRIDGE" | grep -E 'ipv4.nat|ipv4.address'
lxc profile show default         # a root disk on pool "local" and eth0 on lxdbr0
```

If the profile has no root disk: `lxc profile device add default root disk path=/ pool=local`.

### B6. Let bridge traffic through Docker and ufw

Docker sets the forward policy to drop, which silently breaks LXD bridges. These are the two rules the LXD docs give for that. They do not survive a reboot (see "After a reboot").

```bash
sudo iptables -S DOCKER-USER     # the chain must exist
sudo iptables -I DOCKER-USER -i "$LAB_BRIDGE" -j ACCEPT
sudo iptables -I DOCKER-USER -o "$LAB_BRIDGE" -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT

sudo ufw status
```

Only if ufw says `Status: active`:

```bash
sudo ufw allow in on "$LAB_BRIDGE"
sudo ufw route allow in on "$LAB_BRIDGE"
sudo ufw route allow out on "$LAB_BRIDGE"
```

Verify storage and network together with a throwaway container:

```bash
lxc launch ubuntu:24.04 nettest
sleep 15
lxc list nettest                                       # RUNNING, an address in 10.10.10.50-150
lxc exec nettest -- ping -c 2 1.1.1.1                  # replies
lxc exec nettest -- getent hosts cloud-images.ubuntu.com   # an address: DNS works
lxc delete --force nettest
```

### B7. Start the registry on the host

Bound to the bridge address and to localhost only, so it is not exposed on the LAN.

```bash
docker run -d --name registry --restart unless-stopped \
  -p "$BRIDGE_IP:5000:5000" -p 127.0.0.1:5000:5000 registry:2
```

Verify: `curl -s "http://$REGISTRY/v2/_catalog"` prints `{"repositories":[]}`.

### B8. Launch the Kubernetes VM

```bash
lxc init ubuntu:24.04 "$VM_NAME" --vm \
  -c limits.cpu="$VM_CPU" -c limits.memory="$VM_MEMORY" -d root,size="$VM_DISK"
lxc config device override "$VM_NAME" eth0 ipv4.address="$VM_IP"
lxc start "$VM_NAME"

until lxc exec "$VM_NAME" -- true 2>/dev/null; do sleep 5; done   # wait for the VM agent
lxc exec "$VM_NAME" -- cloud-init status --wait
```

Verify:

```bash
lxc list "$VM_NAME"                          # RUNNING, 10.10.10.10
lxc exec "$VM_NAME" -- nproc                 # 4
lxc exec "$VM_NAME" -- free -g | sed -n 2p   # about 11 or 12 GB total
lxc exec "$VM_NAME" -- curl -s "http://$REGISTRY/v2/_catalog"   # {"repositories":[]}
```

### B9. Install Canonical Kubernetes in the VM

First tell containerd that the host registry speaks plain HTTP. The docs put this before bootstrap.

```bash
lxc exec "$VM_NAME" -- mkdir -p "/etc/containerd/hosts.d/$REGISTRY"
lxc exec "$VM_NAME" -- tee "/etc/containerd/hosts.d/$REGISTRY/hosts.toml" >/dev/null <<EOF
server = "http://$REGISTRY"

[host."http://$REGISTRY"]
capabilities = ["pull", "resolve"]
EOF

lxc exec "$VM_NAME" -- snap install k8s --classic --channel="$K8S_CHANNEL"
lxc exec "$VM_NAME" -- k8s bootstrap
lxc exec "$VM_NAME" -- k8s status --wait-ready --timeout 10m
```

Network and DNS are on by default. Storage and the load balancer are not. The `cidrs` form is *(unverified)*.

```bash
lxc exec "$VM_NAME" -- k8s enable local-storage
lxc exec "$VM_NAME" -- k8s set load-balancer.cidrs="$LB_RANGE" load-balancer.l2-mode=true
lxc exec "$VM_NAME" -- k8s enable load-balancer
```

Verify:

```bash
lxc exec "$VM_NAME" -- k8s status                 # cluster status ready; dns, network, local-storage, load-balancer enabled
lxc exec "$VM_NAME" -- k8s kubectl get nodes      # one node, Ready
lxc exec "$VM_NAME" -- k8s kubectl get sc         # a storage class marked (default)
lxc exec "$VM_NAME" -- k8s get load-balancer      # the cidrs you set, l2-mode true
```

## Phase C: Juju controller, Kubernetes cloud, models

### C1. Bootstrap the controller in an LXD container

```bash
juju bootstrap localhost "$JUJU_CONTROLLER"
```

Verify:

```bash
juju controllers                 # lxd-ctl, cloud localhost
juju status -m controller        # one machine, started
lxc list                         # a juju-...-0 container next to the k8s VM
```

### C2. Add the Kubernetes cluster as a second cloud

The controller runs outside the cluster, so the kubeconfig must point at the VM address, not at `127.0.0.1`.

```bash
lxc exec "$VM_NAME" -- k8s config | grep 'server:'     # expect https://10.10.10.10:6443
lxc exec "$VM_NAME" -- k8s config | juju add-k8s "$K8S_CLOUD" --client --controller "$JUJU_CONTROLLER"
```

Verify: `juju clouds --controller "$JUJU_CONTROLLER"` lists both `localhost` and `ck8s`.

### C3. Create the models

```bash
juju add-model travel-lab "$K8S_CLOUD"
juju add-model travel-prod "$K8S_CLOUD"
juju add-model cos "$K8S_CLOUD"
```

Verify:

```bash
juju models                                   # controller, cos, travel-lab, travel-prod
lxc exec "$VM_NAME" -- k8s kubectl get ns     # namespaces cos, travel-lab, travel-prod
```

## Phase D: rocks

Each `services/<name>/rockcraft.yaml` uses the `go-framework` extension: it builds the Go module next to it and runs the binary as a Pebble service on a `bare` base. Rockcraft builds inside an LXD container, so the first pack downloads a build image.

### D1. Pack and push

```bash
make rocks       # for each service: rockcraft pack, then copy to dist/<name>.rock
make push        # for each service: rockcraft.skopeo copy to the registry
```

`make rocks` refuses to run with uncommitted changes, because the image tag is the commit sha. What it runs, per service:

```bash
(cd services/travel-flights && rockcraft pack)
rockcraft.skopeo --insecure-policy copy --dest-tls-verify=false \
  oci-archive:dist/travel-flights.rock "docker://$REGISTRY/travel-flights:<short sha>"
```

Verify:

```bash
source dist/manifest.env && echo "$IMAGE_TAG"
curl -s "http://$REGISTRY/v2/_catalog"                    # {"repositories":["travel-flights","travel-hotels"]}
curl -s "http://$REGISTRY/v2/travel-flights/tags/list"    # the tag equals $IMAGE_TAG
```

### D2. Smoke-test one image

```bash
docker run -d --rm --name rock-smoke -p 127.0.0.1:18080:8080 "localhost:5000/travel-flights:$IMAGE_TAG"
sleep 3
curl -s localhost:18080/healthz              # {"service":"travel-flights","status":"ok"}
curl -s localhost:18080/flights | jq .count  # 6
docker rm -f rock-smoke
```

## Phase E: charms, deploy to lab, promote to prod

### E1. Generate the charms

The Go 12-factor profile generates a complete charm: the `app-image` resource, the `app-port`, `metrics-port` and `metrics-path` options, and the `ingress`, `metrics-endpoint`, `logging` and `grafana-dashboard` relations. Nothing needs editing.

```bash
for svc in $SERVICES; do
  mkdir -p "services/$svc/charm"
  (cd "services/$svc/charm" && charmcraft init --profile go-framework --name "$svc")
done

git add services/*/charm
git commit -m "Add go-framework charms for both services"
```

Verify: `ls services/travel-flights/charm` shows `charmcraft.yaml`, `pyproject.toml`, `requirements.txt`, `tox.ini` and `src/`. `grep -E '^base:|go-framework' services/travel-flights/charm/charmcraft.yaml` shows `base: ubuntu@24.04` and `- go-framework`. If the base is 26.04, delete the directory and run init again with `--base ubuntu@24.04`: the 26.04 track is experimental and uses different environment variables.

### E2. Pack everything from the current commit

The first charm pack is slow: it builds Python dependencies in an LXD container.

```bash
make pack        # rocks and charms; writes services/<name>/charm/version before each charm pack
make push
```

Verify the commit stamp made it into the charm:

```bash
cat dist/manifest.env
unzip -p dist/travel-flights.charm version    # <short sha>-<commit unix time>, equal to CHARM_VERSION
```

### E3. Deploy to travel-lab

```bash
make deploy-lab
juju status -m travel-lab --watch 5s          # Ctrl-C once both apps are active
```

What it runs, per service (deploy the first time, refresh afterwards):

```bash
juju deploy -m travel-lab ./dist/travel-flights.charm travel-flights \
  --resource app-image="$REGISTRY/travel-flights:$IMAGE_TAG"
```

Verify:

```bash
juju status -m travel-lab --format json \
  | jq -r '.applications | to_entries[] | "\(.key) \(.value["application-status"].current) rev=\(.value["charm-rev"]) version=\(.value["charm-version"])"'
# both lines: active, version equal to CHARM_VERSION

lxc exec "$VM_NAME" -- sh -c "curl -s http://\$(k8s kubectl -n travel-lab get svc travel-flights -o jsonpath='{.spec.clusterIP}'):8080/flights" | jq .count   # 6
lxc exec "$VM_NAME" -- sh -c "curl -s http://\$(k8s kubectl -n travel-lab get svc travel-hotels -o jsonpath='{.spec.clusterIP}'):8080/hotels" | jq .count     # 6
```

### E4. Promote the same artifacts to travel-prod

`make promote-prod` uses the same `.charm` files and the same image tag from `dist/`. It refuses unless both services are `active` in travel-lab at exactly that version.

```bash
make promote-prod
juju status -m travel-prod --watch 5s         # Ctrl-C once both apps are active
```

Verify that lab and prod run the same commit:

```bash
for m in travel-lab travel-prod; do
  juju status -m "$m" --format json \
    | jq -r --arg m "$m" '.applications | to_entries[] | "\($m) \(.key) rev=\(.value["charm-rev"]) version=\(.value["charm-version"])"'
done
```

`version` is identical across the two models. `rev` may differ: revision numbers are per model.

## Phase F: COS Lite, relations, Traefik

### F1. Deploy COS Lite into the cos model

```bash
(cd infra/cos && terraform init && terraform apply)
juju status -m cos --watch 10s                # Ctrl-C once everything is active; this is the slowest step
```

Verify:

```bash
juju status -m cos           # alertmanager, catalogue, grafana, loki, otelcol, prometheus, traefik: all active
juju offers -m cos           # includes prometheus-metrics-endpoint, loki-logging, grafana-dashboards
```

### F2. Relate both travel models to COS

Consume each offer once per model, then relate every service to it.

```bash
for m in travel-lab travel-prod; do
  juju consume -m "$m" admin/cos.prometheus-metrics-endpoint
  juju consume -m "$m" admin/cos.loki-logging
  juju consume -m "$m" admin/cos.grafana-dashboards
  for svc in $SERVICES; do
    juju integrate -m "$m" "$svc:metrics-endpoint" prometheus-metrics-endpoint
    juju integrate -m "$m" "$svc:logging" loki-logging
    juju integrate -m "$m" "$svc:grafana-dashboard" grafana-dashboards
  done
done
```

Verify: `juju status -m travel-lab --relations` shows three relations per service to the consumed offers, and the apps return to `active`.

### F3. Traefik ingress in each travel model

Each Traefik takes one address from the load balancer pool.

```bash
for m in travel-lab travel-prod; do
  juju deploy -m "$m" traefik-k8s traefik --channel latest/stable --trust
  for svc in $SERVICES; do
    juju integrate -m "$m" "$svc:ingress" traefik:ingress
  done
done
juju status -m travel-lab --watch 5s          # Ctrl-C once traefik is active
```

Verify from the host (the URLs come from Traefik itself):

```bash
for m in travel-lab travel-prod; do
  juju run -m "$m" traefik/0 show-proxied-endpoints --format json \
    | jq -r '.[].results["proxied-endpoints"] | fromjson | to_entries[] | "\(.key) \(.value.url)"'
done
# one URL per service, like http://10.10.10.201/travel-lab-travel-flights

curl -s http://<traefik lab address>/travel-lab-travel-flights/flights | jq .count     # 6
curl -s http://<traefik prod address>/travel-prod-travel-hotels/hotels | jq .count     # 6
```

### F4. Check metrics, logs and dashboards arrive

```bash
juju run -m cos traefik/0 show-proxied-endpoints --format json \
  | jq -r '.[].results["proxied-endpoints"] | fromjson | to_entries[] | "\(.key) \(.value.url)"'
PROM=<the prometheus/0 URL from the list above>

curl -s "$PROM/api/v1/query" \
  --data-urlencode 'query=count by (juju_model, juju_application) (up == 1)' \
  | jq -r '.data.result[] | "\(.metric.juju_model) \(.metric.juju_application) \(.value[1])"'
# includes travel-lab and travel-prod lines for travel-flights and travel-hotels

curl -s "$PROM/api/v1/query" \
  --data-urlencode 'query=sum by (juju_model, juju_application) (http_requests_total)' | jq '.data.result | length'   # 1 or more, after the curls in F3
```

Grafana:

```bash
juju run -m cos grafana/leader get-admin-password     # prints the URL and the admin password
```

Verify in the browser: log in, then Explore, Loki data source, query `{juju_model="travel-lab"}` shows request log lines. Dashboards lists the Go dashboard that the charms ship.

## Phase G: DORA exporter and dashboard

### G1. Run the exporter on the host

It polls `juju status` for both travel models, so it runs as your user, where the Juju client is logged in. It listens on the bridge address only.

```bash
make build
systemd-run --user --unit=dora-exporter --collect \
  --setenv=PATH="$PATH" --working-directory="$PWD" \
  "$PWD/bin/dora-exporter" --listen "$BRIDGE_IP:$DORA_PORT" \
  --models travel-lab,travel-prod --apps travel-flights,travel-hotels --juju /snap/bin/juju
```

Verify:

```bash
systemctl --user status dora-exporter --no-pager | head -5      # active (running)
curl -s "http://$BRIDGE_IP:$DORA_PORT/metrics" | grep -E '^dora_(deployments_total|application_healthy|charm_revision)'
lxc exec "$VM_NAME" -- curl -s "http://$BRIDGE_IP:$DORA_PORT/healthz"   # reachable from the VM
```

`dora_application_healthy` is 1 for all four model and application pairs. `dora_deployments_total` is 0: whatever is running when the exporter starts is the baseline. Logs: `journalctl --user -u dora-exporter -f`.

### G2. Have Prometheus scrape it

The exporter is outside Kubernetes, so COS needs a static scrape target.

```bash
juju deploy -m cos prometheus-scrape-target-k8s dora-target --channel 3.0/stable \
  --config targets="$BRIDGE_IP:$DORA_PORT" --config job_name=dora \
  --config metrics_path=/metrics --config scheme=http
juju integrate -m cos dora-target:metrics-endpoint prometheus:metrics-endpoint
```

Verify (about a minute later):

```bash
curl -s "$PROM/api/v1/query" --data-urlencode 'query=dora_application_healthy' \
  | jq -r '.data.result[] | "\(.metric.model) \(.metric.application) \(.value[1])"'    # four lines, value 1
```

### G3. Load the dashboard through COS

`cos-configuration-k8s` syncs dashboards from a git repository that the pod can reach. This uses the repository's public HTTPS URL, so `dashboards/dora.json` must be pushed first.

```bash
REPO_URL=$(git remote get-url origin | sed -E 's#^git@github.com:#https://github.com/#; s#\.git$##')
echo "$REPO_URL"

juju deploy -m cos cos-configuration-k8s cos-config --channel 3.0/stable \
  --config git_repo="$REPO_URL" --config git_branch=main --config git_depth=1 \
  --config grafana_dashboards_path=dashboards
juju integrate -m cos cos-config:grafana-dashboards grafana:grafana-dashboard
juju run -m cos cos-config/0 sync-now
```

Verify: in Grafana, Dashboards lists "DORA metrics (travel)". The "Environment (Juju model)" switch at the top changes every panel between `travel-lab` and `travel-prod`. After a later push, run `sync-now` again.

### G4. Produce a deployment and a lead time

Make any change, commit it, and ship it. Lead time is measured from the commit time to the moment the exporter sees the new charm revision.

```bash
$EDITOR services/travel-flights/data.go       # for example, change a price
make test
git commit -am "Change a sample flight price"
make pack push deploy-lab
```

Verify (within 30 seconds of the refresh):

```bash
curl -s "http://$BRIDGE_IP:$DORA_PORT/metrics" | grep -E '^dora_(deployments_total|last_lead_time_seconds|deployed_commit_info)'
```

`dora_deployments_total` is 1 for both services in `travel-lab`, `dora_last_lead_time_seconds` is the seconds since your commit, and `dora_deployed_commit_info` shows the new sha for lab and the old one for prod. Then promote and watch prod catch up:

```bash
make promote-prod
```

### G5. Produce a failed change and a recovery

Point one service at an image tag that does not exist. The charm revision changes, so this counts as a deployment, and the unit never becomes active.

```bash
juju refresh -m travel-lab travel-flights --path dist/travel-flights.charm \
  --resource app-image="$REGISTRY/travel-flights:does-not-exist"
juju status -m travel-lab --watch 5s          # the unit stops being active; Ctrl-C
```

After the failure window (5 minutes by default) the exporter marks the deployment failed and opens an incident:

```bash
curl -s "http://$BRIDGE_IP:$DORA_PORT/metrics" \
  | grep -E '^dora_(deployment_failures_total|incident_open|incidents_total).*travel-flights.*travel-lab'
# failures 1, incident_open 1, incidents 1
```

Restore the good artifacts. When the unit is active again the incident closes and its duration is recorded:

```bash
make deploy-lab
curl -s "http://$BRIDGE_IP:$DORA_PORT/metrics" \
  | grep -E '^dora_(incident_open|time_to_restore_seconds_(sum|count)).*travel-flights.*travel-lab'
# incident_open 0, count 1, sum = seconds the service was down
```

Verify in Grafana: with the environment set to `travel-lab`, the four headline panels show a deployment frequency, a lead time, a change failure rate above zero and a time to restore.

The exporter keeps its state in memory. Restarting it resets the counters and takes a new baseline; Prometheus keeps the history it has already scraped.

## After a reboot

Everything comes back except three things.

```bash
source infra/env.sh
lxc list                                      # the VM and the Juju container should be RUNNING; if not: lxc start <name>

sudo iptables -I DOCKER-USER -i "$LAB_BRIDGE" -j ACCEPT
sudo iptables -I DOCKER-USER -o "$LAB_BRIDGE" -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT

docker start registry                         # only if `docker ps` does not show it
```

Then start the exporter again with the `systemd-run` command from G1.

Verify: `juju status -m travel-lab` shows active apps, and `curl -s "http://$REGISTRY/v2/_catalog"` lists both images.

## Teardown

*(unverified)* Run from the repo root with `source infra/env.sh` done.

```bash
systemctl --user stop dora-exporter
juju kill-controller "$JUJU_CONTROLLER" --no-prompt
lxc delete --force "$VM_NAME"
docker rm -f registry

# Build containers that Rockcraft and Charmcraft left in their own LXD projects
for p in rockcraft charmcraft; do
  lxc list --project "$p" -c n --format csv | xargs -r -n1 lxc delete --force --project "$p"
done

sudo iptables -D DOCKER-USER -i "$LAB_BRIDGE" -j ACCEPT
sudo iptables -D DOCKER-USER -o "$LAB_BRIDGE" -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
sudo ufw delete allow in on "$LAB_BRIDGE"
sudo ufw route delete allow in on "$LAB_BRIDGE"
sudo ufw route delete allow out on "$LAB_BRIDGE"

sudo snap remove --purge juju microcloud lxd
rm -rf ~/.local/share/juju infra/cos/.terraform infra/cos/terraform.tfstate*
make clean
```

The USB disk still holds the ZFS pool. To hand it back, check the device as in B2 and then:

```bash
sudo zpool export local 2>/dev/null || true
sudo wipefs --all "$USB_DISK_ID"
```

Verify: `snap list | grep -E 'lxd|microcloud|juju'` prints nothing, and `ip link show "$LAB_BRIDGE"` says the device does not exist.

## Troubleshooting

| Step | Symptom | What to try |
|---|---|---|
| B3 | `microcloud preseed` rejects the file or the disk | Run `sudo microcloud init` instead. Answer no to more cluster members, pick the USB disk for local storage, say yes to wiping it, and skip anything about Ceph or OVN. |
| B3 | It cannot find the initiator | Replace the `initiator:` line with `initiator_address: <host LAN address>` and add `address: <host LAN address>` under the system. |
| B5 | Instances get no address | `lxc network show lxdbr0` must have `ipv4.nat: "true"` and a DHCP range; the default profile's `eth0` must name `lxdbr0`. |
| B6 | Container has an address but no internet | Docker's forward rules: repeat the two `iptables` commands. Check `sudo ufw status` too. |
| B9 | `k8s set load-balancer.cidrs=...` is rejected | `lxc exec "$VM_NAME" -- k8s set --help`, and check the load balancer how-to in the Canonical Kubernetes docs for the current form. |
| B9 | Image pulls from the registry fail later with an HTTPS error | Inside the VM, check which directory containerd reads: `/etc/containerd/hosts.d` or `/var/snap/k8s/common/etc/containerd/hosts.d`. Put `hosts.toml` in the one that exists. |
| C1 | Juju cannot reach LXD | `snap connections juju \| grep lxd`; if it is not connected: `sudo snap connect juju:lxd lxd:lxd`. |
| C2 | `server:` shows `127.0.0.1` | `k8s config` has a `--server` flag for a custom address: use `lxc exec "$VM_NAME" -- k8s config --server "$VM_IP:6443"` in both commands of C2. |
| C2 | `add-k8s` cannot pick a storage class | Add `--storage <name>`, with the name from `k8s kubectl get sc`. |
| D1 | `rockcraft pack` cannot launch a build instance | `lxc profile show default` must have a root disk and a NIC (B5). Then `rockcraft clean` and retry. |
| E2 | `unzip -p ... version` prints nothing | The charm build skipped the file. Check that `services/<name>/charm/.jujuignore` does not list `version`. |
| E3 | Unit stuck in waiting with an image pull error | `lxc exec "$VM_NAME" -- k8s kubectl -n travel-lab describe pod travel-flights-0`. Usually the registry tag is missing (`make push`) or the `hosts.toml` from B9 is in the wrong directory. |
| F1 | `terraform apply` cannot log in to Juju | `juju whoami` must work in the same shell, and `juju switch "$JUJU_CONTROLLER"` must be the current controller. |
| F1 | You would rather not use Terraform | The archived bundle still deploys older charms: `juju deploy -m cos cos-lite --trust`. The offers then have to be created by hand with `juju offer`. |
| F3 | Traefik says the gateway address is unavailable | The pool is exhausted or the load balancer is off: `lxc exec "$VM_NAME" -- k8s get load-balancer`. |
| G2 | No `dora_` series in Prometheus | From the VM, `curl http://$BRIDGE_IP:$DORA_PORT/metrics` must answer. If it does not, the ufw rule from B6 is missing or the exporter is not listening on the bridge address. |
| G3 | The dashboard does not appear | `juju status -m cos cos-config` for the sync error. The repository URL must be public HTTPS and the branch must contain `dashboards/dora.json`. |
