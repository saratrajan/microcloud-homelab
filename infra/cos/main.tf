# COS Lite in the existing Juju model "cos".
#
# The cos-lite bundle was archived in May 2026; this Terraform module is the
# documented way to deploy it. The module also creates the cross-model offers
# (prometheus-metrics-endpoint, loki-logging, grafana-dashboards, ...).

terraform {
  required_version = ">= 1.11"
  required_providers {
    juju = {
      source  = "juju/juju"
      version = ">= 1.4.0"
    }
  }
}

# With no arguments the provider uses the controller the local juju client
# is logged in to.
provider "juju" {}

data "juju_model" "cos" {
  name  = "cos"
  owner = "admin"
}

module "cos_lite" {
  source = "git::https://github.com/canonical/observability-stack//terraform/cos-lite?ref=tf-cos-lite-3.1.4"

  model = { uuid = data.juju_model.cos.uuid }
  risk  = "stable"

  # Plain HTTP inside the cluster. With internal TLS the Go charms would have
  # to trust a private CA before they could push logs to Loki.
  internal_tls = false

  # Short retention keeps disk use small on a sandbox.
  prometheus = { config = { metrics_retention_time = "2d" } }
  loki       = { config = { "retention-period" = "2" } }
}

output "offers" {
  value = keys(module.cos_lite.offers)
}
