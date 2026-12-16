---
page_title: "Migrating Managed Kubernetes resources from _v1 to _v2"
description: |-
  How to move selectel_mks_cluster_v1 and selectel_mks_nodegroup_v1 to selectel_mks_cluster_v2 and selectel_mks_nodegroup_v2 without recreating the cluster.
---

# Migrating Managed Kubernetes resources from _v1 to _v2

`selectel_mks_cluster_v2` and `selectel_mks_nodegroup_v2` manage Managed Kubernetes clusters and node groups through public API v2. They work with the same clusters and cloud node groups as `selectel_mks_cluster_v1` and `selectel_mks_nodegroup_v1`, so you can switch an existing cluster to `_v2` without recreating it:

- in Terraform 1.8.0 and later, with [`moved` blocks](https://developer.hashicorp.com/terraform/language/moved): the provider converts the `_v1` state itself;
- in earlier versions, by removing the `_v1` resources from the state and importing the `_v2` ones.

Both methods change only the Terraform state. The cluster, its node groups, and nodes stay running.

Before you start:

1. Back up your Terraform state, for example with `terraform state pull > backup.tfstate`.
2. Upgrade to a provider version that includes the `_v2` resources (`terraform init -upgrade`).
3. Run `terraform plan` on your existing `_v1` configuration and make sure it shows no changes.

## What changes in the configuration

### Cluster

| `selectel_mks_cluster_v1` | `selectel_mks_cluster_v2` | Note |
|---|---|---|
| `name` | `name` | The API stores the name in lower case, as in `_v1`: a change of only the letter case is not a change. |
| `region` | `pool` | Required. |
| `project_id` | `project_id` | Optional in `_v2`: if omitted, the `project_id` of the provider configuration is used. |
| `kube_version` | `kube_version` | Format `x.y` or `x.y.z`, without the `v` prefix. |
| `cluster_type`, `zonal` | `cluster_type` | `zonal = true` is `cluster_type = "BASIC"`, `zonal = false` is `cluster_type = "HIGH_AVAILABILITY"`. If both are set, `cluster_type` wins. `zonal` is removed. Upper case only: `BASIC`, `HIGH_AVAILABILITY`, or `HIGH_AVAILABILITY_MULTI_AZ`. |
| — | `workers_type` | Required. Set `"CLOUD"` for a cluster created by `selectel_mks_cluster_v1`. |
| `network_id`, `subnet_id` | `network_id`, `subnet_id` | |
| — | `subnet_cidr`, `kube_pods_cidr`, `kube_service_cidr`, `cloud_subnet_cidr` | New, optional. Do not add them during migration. Adding `subnet_cidr` replaces the cluster; `cloud_subnet_cidr` is only for dedicated clusters. |
| `private_kube_api` | `private_kube_api` | |
| `maintenance_window_start` | `maintenance_window_start` | |
| `enable_autorepair` | `enable_autorepair` | |
| `enable_patch_version_auto_upgrade` | `enable_patch_version_auto_upgrade` | |
| `enable_pod_security_policy` | — | Removed: API v2 does not support it. Remove it from the configuration. |
| `cni_type` | `cni_type` | Upper case only: `CALICO` or `CILIUM`. |
| `cni_cilium_settings { ... }` | `cni_cilium_settings = { ... }` | Nested attribute, written with `=`. |
| `feature_gates` | `kubernetes_options.feature_gates` | |
| `admission_controllers` | `kubernetes_options.admission_controllers` | |
| `enable_audit_logs` | `kubernetes_options.audit_logs.enabled` | |
| `oidc { ... }` | `kubernetes_options.oidc = { ... }` | Same nested arguments. |
| `kube_api_ip`, `status`, `maintenance_window_end` | the same, plus `router_id` | Read-only. |
| `timeouts { ... }` | `timeouts { ... }` | Same syntax. The `update` default is `2h` instead of `60m`; `create` and `delete` stay `60m`. Timeouts are not moved; see the note below before adding the block. |

### Node group

| `selectel_mks_nodegroup_v1` | `selectel_mks_nodegroup_v2` | Note |
|---|---|---|
| `cluster_id` | `cluster_id` | Can reference either `selectel_mks_cluster_v1` or `selectel_mks_cluster_v2`. |
| `project_id` | `project_id` | Optional in `_v2`: if omitted, the `project_id` of the provider configuration is used. |
| `region` | `pool` | Required. Set it to the pool of the cluster, for example, `selectel_mks_cluster_v2.cluster_1.pool`. |
| `availability_zone` | `segment` | |
| `nodes_count` | `nodes_count` | |
| `flavor_id`, `cpus`, `ram_mb`, `volume_gb`, `volume_type`, `local_volume` | `cloud_nodegroup_config = { ... }` | Same names inside the nested attribute. Switching from `cpus`/`ram_mb` to `flavor_id` replaces the node group. |
| `affinity_policy`, `keypair_name` | — | Removed. Remove them from the configuration. |
| — | `dedicated_nodegroup_config`, `cidr` | For dedicated node groups only. Do not set them for a `_v1` cloud node group. |
| `labels` | `labels` | Removing `labels` from the configuration removes labels from the nodes. |
| `taints { ... }` | `taints = [{ ... }]` | List of objects instead of repeated blocks. Removing `taints` removes taints from the nodes. |
| `enable_autoscale`, `autoscale_min_nodes`, `autoscale_max_nodes` | the same | `enable_autoscale` defaults to `false`, so set it and both limits explicitly if autoscaling is on. |
| `user_data`, `install_nvidia_device_plugin`, `preemptible` | the same | `install_nvidia_device_plugin` is optional in `_v2`. |
| `nodegroup_type`, `nodes`, `status` | the same | Read-only. |
| `timeouts { ... }` | `timeouts { ... }` | Same syntax and `60m` defaults; for a dedicated node group, `create` and `update` default to `160m`. Not moved, as for the cluster. |

### Data sources

| `_v1` data source | `_v2` data source | Note |
|---|---|---|
| `selectel_mks_kube_versions_v1` | `selectel_mks_kube_versions_v2` | Replace `region` with `pool`. `project_id` is optional. |
| `selectel_mks_feature_gates_v1` | `selectel_mks_feature_gates_v2` | Replace `region` with `pool`. Replace `filter { kube_version = ... }` with the top-level `kube_version` argument. |
| `selectel_mks_admission_controllers_v1` | `selectel_mks_admission_controllers_v2` | Replace `region` with `pool`. Replace `filter { kube_version = ... }` with the top-level `kube_version` argument. |
| `selectel_mks_kubeconfig_v1` | `selectel_mks_kubeconfig_v2` | Replace `region` with `pool`. All connection attributes (`raw_config`, `server`, `cluster_ca_cert`, `client_cert`, `client_key`) are sensitive, so any `output` referencing them must set `sensitive = true`. |

## Example

Before:

```hcl
resource "selectel_mks_cluster_v1" "cluster_1" {
  name                              = "cluster-1"
  project_id                        = selectel_vpc_project_v2.project_1.id
  region                            = "ru-7"
  kube_version                      = "1.32.3"
  zonal                             = false
  enable_patch_version_auto_upgrade = true
  feature_gates                     = ["TopologyAwareHints"]
  enable_audit_logs                 = true
}

resource "selectel_mks_nodegroup_v1" "nodegroup_1" {
  cluster_id        = selectel_mks_cluster_v1.cluster_1.id
  project_id        = selectel_mks_cluster_v1.cluster_1.project_id
  region            = selectel_mks_cluster_v1.cluster_1.region
  availability_zone = "ru-7a"
  nodes_count       = 3
  cpus              = 2
  ram_mb            = 4096
  volume_gb         = 32
  volume_type       = "fast.ru-7a"
  keypair_name      = "ssh-key"
  labels = {
    "label-key0" = "label-value0"
  }
  taints {
    key    = "test-key-0"
    value  = "test-value-0"
    effect = "NoSchedule"
  }
  install_nvidia_device_plugin = false
}
```

After:

```hcl
moved {
  from = selectel_mks_cluster_v1.cluster_1
  to   = selectel_mks_cluster_v2.cluster_1
}

moved {
  from = selectel_mks_nodegroup_v1.nodegroup_1
  to   = selectel_mks_nodegroup_v2.nodegroup_1
}

resource "selectel_mks_cluster_v2" "cluster_1" {
  name                              = "cluster-1"
  project_id                        = selectel_vpc_project_v2.project_1.id
  pool                              = "ru-7"
  kube_version                      = "1.32.3"
  cluster_type                      = "HIGH_AVAILABILITY"
  workers_type                      = "CLOUD"
  enable_patch_version_auto_upgrade = true
  kubernetes_options = {
    feature_gates = ["TopologyAwareHints"]
    audit_logs = {
      enabled = true
    }
  }
}

resource "selectel_mks_nodegroup_v2" "nodegroup_1" {
  cluster_id  = selectel_mks_cluster_v2.cluster_1.id
  project_id  = selectel_mks_cluster_v2.cluster_1.project_id
  pool        = selectel_mks_cluster_v2.cluster_1.pool
  segment     = "ru-7a"
  nodes_count = 3
  cloud_nodegroup_config = {
    cpus        = 2
    ram_mb      = 4096
    volume_gb   = 32
    volume_type = "fast.ru-7a"
  }
  labels = {
    "label-key0" = "label-value0"
  }
  taints = [
    {
      key    = "test-key-0"
      value  = "test-value-0"
      effect = "NoSchedule"
    },
  ]
  install_nvidia_device_plugin = false
}
```

## Move with `moved` blocks (Terraform 1.8.0 and later)

1. Replace `selectel_mks_cluster_v1` and `selectel_mks_nodegroup_v1` with the equivalent `_v2` resources from the tables above, replacing `region` with `pool` on both the cluster and every node group. Keep the resource names, or use new ones in the `to` addresses.
2. Do not add new optional arguments (such as `kube_pods_cidr`, `kube_service_cidr`, or `timeouts`) in the same run. Add them only after the move finishes cleanly.
3. Add a `moved` block for each resource you are migrating. You can move the cluster and its node groups together, or move them one by one: a `_v1` node group can reference `selectel_mks_cluster_v2.<name>.id` and a `_v2` node group can reference `selectel_mks_cluster_v1.<name>.id`.
4. Run `terraform plan` **with refresh enabled** (do not pass `-refresh=false`). Check that every migrated resource shows `has moved to` and no create, update, destroy, or replace actions, except the in-place updates described below.
   - **Stop if the plan proposes to create, replace, or destroy any resource.** Do not run `terraform apply`; compare your `_v2` arguments with the existing `_v1` configuration and state.
   - If you kept a `timeouts` block in the `_v2` configuration, the plan shows one in-place update because `timeouts` is not copied from `_v1`. Applying it writes only the timeout settings into state, and the next plan is empty. Explicit `labels = {}` or `taints = []` when `_v1` had none also plan one in-place update.
5. Run `terraform apply` to record the moved state.
6. Run `terraform plan` again and verify it reports no changes.
7. Delete the `moved` blocks once every workspace that uses the configuration has applied them. A shared module should keep them until all callers have migrated.

The provider moves state only from the `_v1` resources of the Selectel provider. A `moved` block from another provider fails with `Unable to Move Resource State`.

### Warning about `-refresh=false` and `subnet_cidr`

The state move converts `_v1` state locally without API calls and leaves the new `_v2`-only fields (`kube_pods_cidr`, `kube_service_cidr`, `subnet_cidr`, `cloud_subnet_cidr`, `router_id`) null. During the first `terraform plan` with refresh enabled, the provider reads `kube_pods_cidr`, `kube_service_cidr`, and `router_id` from the API.

- If you run `terraform plan -refresh=false` while `kube_pods_cidr` or `kube_service_cidr` is set in the configuration, Terraform sees null in state and plans to **replace the cluster**. Always run the first plan after `moved` with refresh enabled.
- The API does not return `subnet_cidr`, so adding `subnet_cidr` to a migrated cluster replaces it both with and without refresh, unless `subnet_cidr` is listed in `lifecycle.ignore_changes`.

## Remove and import (Terraform earlier than 1.8.0)

1. Remove the `_v1` resources from the state without destroying them:
   - in Terraform 1.7.x, replace each `_v1` resource in the configuration with a `removed` block, and in the same change do steps 2 and 3 with `import` blocks, so that one `terraform apply` forgets the `_v1` resources and imports the `_v2` ones:

     ```hcl
     removed {
       from = selectel_mks_nodegroup_v1.nodegroup_1

       lifecycle {
         destroy = false
       }
     }

     removed {
       from = selectel_mks_cluster_v1.cluster_1

       lifecycle {
         destroy = false
       }
     }
     ```

   - in earlier versions, run `terraform state rm selectel_mks_nodegroup_v1.nodegroup_1 selectel_mks_cluster_v1.cluster_1` and replace the `_v1` resources in the configuration before the next `terraform plan`, otherwise the plan creates them again.
2. Add the `_v2` resources to the configuration as shown in the tables above.
3. Import the resources with `terraform import` or, in Terraform 1.5.0+, an `import` block with `id`. Set `project_id` and `region` in the provider configuration or `INFRA_PROJECT_ID` and `INFRA_REGION`. The IDs are:
     - cluster: `<cluster_id>`
     - node group: `<cluster_id>/<nodegroup_id>`

   See the **Import** sections of [selectel_mks_cluster_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/mks_cluster_v2) and [selectel_mks_nodegroup_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/mks_nodegroup_v2) for full examples.
4. Run `terraform plan` and verify that it only imports and forgets resources, with no create, update, destroy, or replace actions, before running `terraform apply`.

An import, unlike `moved`, cannot restore fields that the API does not return:

- for a cluster configured with `subnet_cidr`, add `subnet_cidr` to `lifecycle.ignore_changes` (or omit it), otherwise the plan replaces the cluster;
- for a cloud node group configured with `cloud_nodegroup_config.cpus` and `cloud_nodegroup_config.ram_mb`, add `cloud_nodegroup_config.cpus` and `cloud_nodegroup_config.ram_mb` to `lifecycle.ignore_changes` (or switch the configuration to `cloud_nodegroup_config.flavor_id` with the existing flavor ID), otherwise the plan replaces the node group;
- for a dedicated node group configured with `dedicated_nodegroup_config.currency`, add `dedicated_nodegroup_config.currency` to `lifecycle.ignore_changes` (or omit it), otherwise the plan replaces the node group.
