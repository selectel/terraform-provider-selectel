## 9.12.3 (Unreleased)

BUG FIXES:

* Fix the TTL in `selectel_private_dns_zone_v1` when it is not specified: the provider sent `0` instead of the documented defaults. Now a record without `ttl` uses the zone TTL (`-1` in the state), and a zone without `ttl` uses 3600 seconds. Removing `ttl` from the configuration resets it to the default.

NOTES:

* `selectel_private_dns_zone_v1`: if `ttl` is not specified for an existing zone or its records, the next `plan` will show `ttl` changing from `0` to the default. To keep the zero TTL, specify `ttl = 0`.
* `selectel_private_dns_zone_v1`: the state is upgraded automatically to a new schema version, and records created by Selectel are removed from it. The records themselves are not deleted. After the first `apply`, earlier provider versions cannot read this state, so back it up if you may need to downgrade.

## 9.12.1 (December 25, 2026)

BUG FIXES:

* Fix permanent drift of `selectel_private_dns_zone_v1` when the zone is connected to a network: records created automatically by Selectel are no longer added to `records` and deleted on apply ([#470](https://github.com/selectel/terraform-provider-selectel/pull/470)).

## 9.12.0 (December 22, 2026)

FEATURES:

* Add Managed Kubernetes resources on API v2 implemented with Terraform Plugin Framework, including custom cluster network CIDRs, dedicated node groups, `moved` state migration from `_v1` (Terraform 1.8.0+), and identity-based import (Terraform 1.12.0+) ([#452](https://github.com/selectel/terraform-provider-selectel/pull/452), [#458](https://github.com/selectel/terraform-provider-selectel/pull/458), [#461](https://github.com/selectel/terraform-provider-selectel/pull/461), [#462](https://github.com/selectel/terraform-provider-selectel/pull/462), [#463](https://github.com/selectel/terraform-provider-selectel/pull/463)):
  * `selectel_mks_cluster_v2`
  * `selectel_mks_nodegroup_v2`
* Add Managed Kubernetes data sources on API v2 implemented with Terraform Plugin Framework ([#453](https://github.com/selectel/terraform-provider-selectel/pull/453)):
  * `selectel_mks_admission_controllers_v2`
  * `selectel_mks_feature_gates_v2`
  * `selectel_mks_kube_versions_v2`
  * `selectel_mks_kubeconfig_v2`
* Add the Managed Kubernetes `_v1` to `_v2` migration guide (`migrating_mks_to_v2`).
* Add the `selectel_dedicated_price_plan_v1` data source ([#459](https://github.com/selectel/terraform-provider-selectel/pull/459)).

## 9.11.0 (December 17, 2026)

FEATURES:

* Add versioning support to `selectel_secretsmanager_certificate_v1` and `selectel_secretsmanager_secret_v1` ([#450](https://github.com/selectel/terraform-provider-selectel/pull/450)).
* Add support for dedicated node groups to `selectel_mks_nodegroup_v2` ([#462](https://github.com/selectel/terraform-provider-selectel/pull/462)).
* Add custom pod, service, and node subnet CIDRs to `selectel_mks_cluster_v2` ([#463](https://github.com/selectel/terraform-provider-selectel/pull/463)).

BUG FIXES:

* Update github.com/selectel/secretsmanager-go to v0.4.0: clearing `description` of a `selectel_secretsmanager_secret_v1` secret now actually removes it ([#464](https://github.com/selectel/terraform-provider-selectel/pull/464)).

IMPROVEMENTS:

* Update github.com/selectel/secretsmanager-go to v0.4.0 with clearer API errors: a plain-text 404 is now reported as `NOT_FOUND` instead of `INTERNAL_APP_ERROR`, and `UNAUTHORIZED` is no longer reported as `INTERNAL_SERVER_ERROR` ([#464](https://github.com/selectel/terraform-provider-selectel/pull/464)).

## 9.10.1 (December 11, 2026)

IMPROVEMENTS:

* Update dbaas docs: add PGVector type, fix syntax errors, set the latest versions in the examples ([#455](https://github.com/selectel/terraform-provider-selectel/pull/455))

## 9.10.0 (December 7, 2026)

FEATURES:

* Add new resources implemented with Terraform Plugin Framework ([#454](https://github.com/selectel/terraform-provider-selectel/pull/454)):
  * `selectel_compute_instance_v2`
  * `selectel_compute_flavor_v2`
  * `selectel_compute_servergroup_v2`
  * `selectel_compute_keypair_v2`
  * `selectel_compute_volume_attach_v2`
  * `selectel_compute_interface_attach_v2`
* Add new data sources implemented with Terraform Plugin Framework ([#454](https://github.com/selectel/terraform-provider-selectel/pull/454)):
  * `selectel_compute_instance_v2`
  * `selectel_compute_flavor_v2`
  * `selectel_compute_servergroup_v2`
  * `selectel_compute_keypair_v2`
  * `selectel_compute_availability_zones_v2`

IMPROVEMENTS:

* `selectel_compute_volume_v3`: deleting an attached network volume now detaches it from its cloud servers before deleting it, instead of failing ([#454](https://github.com/selectel/terraform-provider-selectel/pull/454)).

## 9.9.0 (December 3, 2026)

BUG FIXES:

* Update github.com/selectel/iam-go to v0.11.0 with proxy support via environment variables ([#448](https://github.com/selectel/terraform-provider-selectel/pull/448)).
* Update github.com/selectel/domains-go to v1.1.1 with correct `Content-Type` header in API requests ([#457](https://github.com/selectel/terraform-provider-selectel/pull/457)).
* Add "RUNNING/CREATING" as one of the intermediate states (statuses) in `WaitForDBaaSV2DatastoreRunningActive` so that the ClickHouse cluster can be successfully created. ([#456](https://github.com/selectel/terraform-provider-selectel/pull/456))

## 9.8.0 (November 17, 2026)

IMPROVEMENTS:

* `selectel_vpc_project_v2`: `quotas` values are now refreshed from the API, so changes made outside of Terraform are detected. Only quotas specified in the configuration are tracked ([#444](https://github.com/selectel/terraform-provider-selectel/pull/444)).

BUG FIXES:

* `selectel_vpc_project_v2`: import now populates `quotas` with the project's current quotas, so they appear in configuration generated with `terraform plan -generate-config-out` ([#444](https://github.com/selectel/terraform-provider-selectel/pull/444)).
* `selectel_vpc_project_v2`: removing the `quotas` block from the configuration no longer fails with `got empty quotas`. Terraform stops managing quotas in this case and leaves the project's actual quotas unchanged; `plan` shows `quotas` being removed ([#444](https://github.com/selectel/terraform-provider-selectel/pull/444)).

NOTES:

* `selectel_vpc_project_v2`: if quota values in your configuration differ from the project's actual quotas (for example, they were changed outside of Terraform), the next `plan` will show a diff to restore the configured values. Review the plan before applying.
* `selectel_vpc_project_v2`: when a project is imported into a configuration without a `quotas` block, the first `plan` shows `quotas` being removed. Applying it does not change the project's quotas.

## 9.7.0 (November 11, 2026)

FEATURES:

* Add the `enabled` argument to `selectel_iam_user_v1` to enable and disable local panel users ([#431](https://github.com/selectel/terraform-provider-selectel/pull/431)).

## 9.6.0 (November 3, 2026)

FEATURES:

* Add new resources ([#435](https://github.com/selectel/terraform-provider-selectel/pull/435)):
  * `selectel_dbaas_opensearch_datastore_v2`

## 9.5.0 (October 30, 2026)

FEATURES:

* Add new resources implemented with Terraform Plugin Framework ([#445](https://github.com/selectel/terraform-provider-selectel/pull/445)):
  * `selectel_filestorage_share_v2`
  * `selectel_filestorage_share_access_v2`
* Add new data sources implemented with Terraform Plugin Framework ([#445](https://github.com/selectel/terraform-provider-selectel/pull/445)):
  * `selectel_filestorage_share_v2`
  * `selectel_filestorage_availability_zones_v2`

BUG FIXES:

* Add sweepers for the file storage shares and the test projects with their DBaaS datastores that acceptance runs leave behind ([#445](https://github.com/selectel/terraform-provider-selectel/pull/445)).

## 9.4.1 (October 22, 2026)

BUG FIXES:

* Fix the permanent diff on `records` of `selectel_private_dns_zone_v1` caused by the API returning records in an undefined order ([#443](https://github.com/selectel/terraform-provider-selectel/pull/443)).

## 9.4.0 (October 21, 2026)

FEATURES:

* Add new resources implemented with Terraform Plugin Framework ([#442](https://github.com/selectel/terraform-provider-selectel/pull/442)):
  * `selectel_compute_image_v2`
  * `selectel_compute_image_access_v2`
  * `selectel_compute_image_access_accept_v2`
* Add new data sources implemented with Terraform Plugin Framework ([#442](https://github.com/selectel/terraform-provider-selectel/pull/442)):
  * `selectel_compute_image_v2`
  * `selectel_compute_image_ids_v2`

BUG FIXES:

* DBaaS resources: an object that is created but does not become active, such as a datastore in `ERROR`, now stays in the state as tainted, so Terraform can replace or destroy it ([#442](https://github.com/selectel/terraform-provider-selectel/pull/442)).
* `selectel_compute_volume_v3`: a temporary API error, such as `503` or `429`, while Terraform waits for the volume no longer fails the operation and does not taint the volume ([#442](https://github.com/selectel/terraform-provider-selectel/pull/442)).
* `selectel_compute_volume_v3`: shrinking the volume or removing IOPS no longer fails the plan when the volume is replaced because of a value known only after apply ([#442](https://github.com/selectel/terraform-provider-selectel/pull/442)).

## 9.3.2 (October 16, 2026)

BUG FIXES:

* Fix acceptance tests and add sweepers for the resources they leave behind ([#441](https://github.com/selectel/terraform-provider-selectel/pull/441)).
* Fix the empty `flavor` attribute of `selectel_dbaas_redis_datastore_v1` ([#441](https://github.com/selectel/terraform-provider-selectel/pull/441)).
* Fix the permanent diff on `client_secret` of `selectel_iam_oidc_federation_v1` ([#441](https://github.com/selectel/terraform-provider-selectel/pull/441)).
* Fix `is_recursor_enabled` of `selectel_private_dns_service_v1` not being read from the API ([#441](https://github.com/selectel/terraform-provider-selectel/pull/441)).

## 9.3.1 (October 15, 2026)

BUG FIXES:

* Fix acceptance tests ([#440](https://github.com/selectel/terraform-provider-selectel/pull/440)).

## 9.3.0 (October 14, 2026)

FEATURES:

* Add `roles` argument to `selectel_dbaas_user_v1` resource ([#437](https://github.com/selectel/terraform-provider-selectel/pull/437))
* Add `settings` argument to `selectel_dbaas_user_v1` resource ([#437](https://github.com/selectel/terraform-provider-selectel/pull/437))
* Add new data sources ([#437](https://github.com/selectel/terraform-provider-selectel/pull/437)):
  * `selectel_dbaas_roles_v1`
  * `selectel_dbaas_user_setting_parameter_v1`

BUG FIXES:

* `selectel_dbaas_postgresql_datastore_v1`, `selectel_dbaas_mysql_datastore_v1`, `selectel_dbaas_redis_datastore_v1`, `selectel_dbaas_kafka_datastore_v1`: set `security_groups` as `Computed` to prevent permanent drift. API requires at least one security group per cluster and creates a default group automatically when none are specified. ([#437](https://github.com/selectel/terraform-provider-selectel/pull/437))

## 9.2.0 (October 14, 2026)

FEATURES:

* Add new resource `selectel_compute_volume_v3` implemented with Terraform Plugin Framework ([#438](https://github.com/selectel/terraform-provider-selectel/pull/438)).
* Add new data sources implemented with Terraform Plugin Framework ([#438](https://github.com/selectel/terraform-provider-selectel/pull/438)):
  * `selectel_compute_volume_v3`
  * `selectel_compute_volume_type_v3`
  * `selectel_compute_snapshot_v3`

IMPROVEMENTS:

* Mark the provider `password` argument as sensitive ([#438](https://github.com/selectel/terraform-provider-selectel/pull/438)).

## 9.1.0 (October 13, 2026)

FEATURES:

* Add new resources ([#439](https://github.com/selectel/terraform-provider-selectel/pull/439)):
  * `selectel_vpc_public_subnet_v2`
  * `selectel_vpc_network_v2`
  * `selectel_vpc_network_subnet_v2`
  * `selectel_vpc_network_subnet_route_v2`
  * `selectel_vpc_port_v2`
  * `selectel_vpc_port_forwarding_v2`
  * `selectel_vpc_port_secgroup_associate_v2`
  * `selectel_vpc_floatingip_associate_v2`
  * `selectel_vpc_router_v2`
  * `selectel_vpc_router_interface_v2`
  * `selectel_vpc_router_route_v2`
  * `selectel_vpc_router_routes_v2`
  * `selectel_vpc_rbac_policy_v2`
  * `selectel_vpc_secgroup_v2`
  * `selectel_vpc_secgroup_rule_v2`
* Add new data sources ([#439](https://github.com/selectel/terraform-provider-selectel/pull/439)):
  * `selectel_vpc_network_v2`
  * `selectel_vpc_network_subnet_v2`
  * `selectel_vpc_port_v2`
  * `selectel_vpc_router_v2`
  * `selectel_vpc_secgroup_v2`

  These resources and data sources replace the corresponding resources and data sources of the OpenStack provider. For the exact mapping and migration steps, see the [upgrade guide](https://registry.terraform.io/providers/selectel/selectel/latest/docs/guides/upgrading_to_version_9_1).

DEPRECATIONS:

* `selectel_vpc_subnet_v2` (resource): deprecated and will be removed in a future major release. Use `selectel_vpc_public_subnet_v2` instead ([#439](https://github.com/selectel/terraform-provider-selectel/pull/439)).

## 9.0.0 (October 12, 2026)

BREAKING CHANGES:

* Switched the provider to plugin protocol 6. Terraform 1.1.5 or later is now required. Resources and data sources are unchanged. ([#436](https://github.com/selectel/terraform-provider-selectel/pull/436))

## 8.6.0 (October 2, 2026)

FEATURES:

* Add new resources ([#429](https://github.com/selectel/terraform-provider-selectel/pull/429)):
  * `selectel_dbaas_clickhouse_datastore_v2`
  * `selectel_dbaas_clickhouse_shard_group_v2`
* Add new data sources ([#429](https://github.com/selectel/terraform-provider-selectel/pull/429)):
  * `selectel_dbaas_clickhouse_configuration_parameter_v2`
  * `selectel_dbaas_datastore_type_v2`
  * `selectel_dbaas_flavor_v2`

## 8.5.0 (September 30, 2026)

IMPROVEMENTS:

* Switched documentation to auto-generation via `tfplugindocs` ([#432](https://github.com/selectel/terraform-provider-selectel/pull/432))

## 8.4.0 (September 21, 2026)

BUG FIXES:

* `selectel_mks_cluster_v1`: do not force cluster replacement when `cni_type` is missing from the state after a provider upgrade. ([#424](https://github.com/selectel/terraform-provider-selectel/pull/424))
* `selectel_dedicated_server_v1`: fix `user_data` permanent drift caused by HTML entity encoding in API responses. The provider now decodes HTML entities on read so the state always contains the human-readable form. ([#419](https://github.com/selectel/terraform-provider-selectel/pull/419))
* `selectel_dedicated_server_v1`: fix `disk_name` not persisted to state for non-RAID partition configs. When the API response lacks intermediate partition items, the provider now falls back to preserving `disk_name` from the existing Terraform state. ([#419](https://github.com/selectel/terraform-provider-selectel/pull/419))
* `selectel_dedicated_public_subnet_v1`: fix IPv6 subnets causing `json: cannot unmarshal number into Go struct field Subnet.result.free of type int` by updating `dedicated-go` to v2.1.3. ([#423](https://github.com/selectel/terraform-provider-selectel/pull/423))
* `selectel_dedicated_public_subnet_v1`: fix `broadcast` and `gateway` attributes being set to the literal `<nil>` string for subnets without a `broadcast` or `gateway` address (e.g. IPv6). ([#423](https://github.com/selectel/terraform-provider-selectel/pull/423))

DEPRECATIONS:

* `selectel_domains_domain_v1` (data source): deprecated and will be removed in a future version. Use `selectel_domains_zone_v2` instead. ([#425](https://github.com/selectel/terraform-provider-selectel/pull/425))
* `selectel_domains_domain_v1` (resource): deprecated and will be removed in a future version. Use `selectel_domains_zone_v2` instead. ([#425](https://github.com/selectel/terraform-provider-selectel/pull/425))
* `selectel_domains_record_v1` (resource): deprecated and will be removed in a future version. Use `selectel_domains_rrset_v2` instead. ([#425](https://github.com/selectel/terraform-provider-selectel/pull/425))

## 8.3.1 (August 10, 2026)

BUG FIXES:

* `selectel_mks_cluster_v1`: fix `oidc`, `feature_gates`, `admission_controllers` and `enable_pod_security_policy` being reset when another kubernetes option is changed. ([#420](https://github.com/selectel/terraform-provider-selectel/pull/420))
* `selectel_mks_cluster_v1`: read `feature_gates` and `admission_controllers` back from the API. ([#420](https://github.com/selectel/terraform-provider-selectel/pull/420))

## 8.3.0 (August 6, 2026)

BUG FIXES:

* `selectel_dedicated_server_v1`: fix an issue where `private_subnet_id` and `private_subnet_ip` were not applied during OS reinstallation. ([#410](https://github.com/selectel/terraform-provider-selectel/pull/410))

IMPROVEMENTS:

* Update Go version to 1.26 ([#416](https://github.com/selectel/terraform-provider-selectel/pull/416))
* Add `go fix ./...` check to CI workflow ([#416](https://github.com/selectel/terraform-provider-selectel/pull/416))

## 8.2.4 (July 31, 2026)

IMPROVEMENTS:

* `selectel_private_dns_service_v1`: clarify description of `is_recursor_enabled` in docs ([#413](https://github.com/selectel/terraform-provider-selectel/pull/413))
* `selectel_domains_rrset_v2`: add double quote validation for content of `TXT` record ([#412](https://github.com/selectel/terraform-provider-selectel/pull/412))

## 8.2.3 (July 10, 2026)

IMPROVEMENTS:

* Update documentation for `selectel_vpc_public_port_v1` resource ([#408](https://github.com/selectel/terraform-provider-selectel/pull/408))

## 8.2.2 (July 9, 2026)

BUG FIXES:

* Fix `enable_patch_version_auto_upgrade = false` being ignored for HA/Multi-AZ clusters in `selectel_mks_cluster_v1`. ([#409](https://github.com/selectel/terraform-provider-selectel/pull/409))
* Eliminate unnecessary diff when the `enable_patch_version_auto_upgrade` is not specified. ([#409](https://github.com/selectel/terraform-provider-selectel/pull/409))

## 8.2.1 (July 2, 2026)

BUG FIXES:

* Fix optional `service` attribute for `selectel_global_router_zone_v1` datasource.
  Previously, this attribute was used for filtering on every read. ([#406](https://github.com/selectel/terraform-provider-selectel/pull/406))

* Added handling for cases when several zones are found or no zone is found. ([#406](https://github.com/selectel/terraform-provider-selectel/pull/406))

## 8.2.0 (July 1, 2026)

FEATURES:

* Add `selectel_vpc_public_port_v1` resource ([#403](https://github.com/selectel/terraform-provider-selectel/pull/403))

## 8.1.1 (June 16, 2026)

BUG FIXES:

* Fix perpetual diff for existing clusters migrating from `zonal` to `cluster_type` argument in `selectel_mks_cluster_v1`

## 8.1.0 (June 4, 2026)

FEATURES:

* Add `is_recursor_enabled` argument to `selectel_private_dns_service_v1` resource ([#399](https://github.com/selectel/terraform-provider-selectel/pull/399))

IMPROVEMENTS:

* Add `cluster_type` argument to `selectel_mks_cluster_v1` documentation ([#401](https://github.com/selectel/terraform-provider-selectel/pull/401))

DEPRECATED:

* Deprecate `zonal` argument in `selectel_mks_cluster_v1` resource ([#402](https://github.com/selectel/terraform-provider-selectel/pull/402))

## 8.0.1 (May 28, 2026)

BUG FIXES:

* Fix optional parameters for `selectel_global_router_vpc_subnet_v1`, `selectel_global_router_dedicated_subnet_v1` resources in global_router_go sdk ([#395](https://github.com/selectel/terraform-provider-selectel/pull/395))

## 8.0.0 (May 28, 2026)

FEATURES:

* Add resources: `selectel_dedicated_private_subnet_v1`, `selectel_dedicated_ssh_key_v1`
* Add data sources: `selectel_dedicated_private_subnet_v1`, `selectel_dedicated_servers_v1`
* Add arguments: `private_subnet_id`, `private_subnet_ip`, `add_private_vlan` and `power_state` to `selectel_dedicated_server_v1`
* Add `count` argument to `soft_raid_config` in `selectel_dedicated_server_v1`
* Add `disk_name` argument to `partitions_config` in `selectel_dedicated_server_v1`

## 7.8.1 (May 28, 2026)

BUG FIXES:

* Add support for `fast2` volume type in MKS nodegroup quota checks

IMPROVEMENTS:

* Update Go version to 1.25.0
* Update `golang.org/x/*` dependencies
* Update `golangci-lint-action` to v2.4.0

## 7.8.0 (May 19, 2026)

FEATURES:

* Add `cluster_type` argument for `selectel_mks_cluster_v1` ([#392](https://github.com/selectel/terraform-provider-selectel/pull/392)):
  * Support `BASIC`, `HIGH_AVAILABILITY`, and `HIGH_AVAILABILITY_MULTI_AZ` cluster types
  * `cluster_type` takes precedence over legacy `zonal` argument
  * Mark `zonal` as deprecated

BUG FIXES:

* Fix quota check to support regions without `mks_cluster_regional` quota ([#392](https://github.com/selectel/terraform-provider-selectel/pull/392))

## 7.7.0 (May 19, 2026)

FEATURES:

* Add `SAML` group mapping resource, extend `SAML` federation resource ([#378](https://github.com/selectel/terraform-provider-selectel/pull/378))
* Add `OIDC` federations resources ([#389](https://github.com/selectel/terraform-provider-selectel/pull/389))

BUG FIXES:

* Update `google.golang.org/grpc` to `v1.79.3` ([#386](https://github.com/selectel/terraform-provider-selectel/pull/386))
* Pin `aquasec/trivy` to `0.69.3` ([#387](https://github.com/selectel/terraform-provider-selectel/pull/387))

IMPROVEMENTS:

* Clarify `network_id` usage in `selectel_vpc_subnet_v2` ([#388](https://github.com/selectel/terraform-provider-selectel/pull/388))

## 7.6.0 (March 12, 2026)

FEATURES:
* Add cilium CNI parameters support for MKS clusters ([#383](https://github.com/selectel/terraform-provider-selectel/pull/383)):
  * Add `cni_type` argument for `selectel_mks_cluster_v1`
  * Add nested resource `cilium_cni_settings` with parameters `envoy_daemonset` and `hubble_relay`

## 7.5.5 (March 10, 2026)

IMPROVEMENTS:

* Add documentation for `global_router` import ([#379](https://github.com/selectel/terraform-provider-selectel/pull/379))
* Add user-agent to `selvpcclient-go` ([#381](https://github.com/selectel/terraform-provider-selectel/pull/381))

## 7.5.4 (February 18, 2026)

BUG FIXES:

* Fix `selectel_craas_token_v2` resource to recreate expired/revoked tokens instead of failing ([#377](https://github.com/selectel/terraform-provider-selectel/pull/377))
* Update `craas-go` to v0.4.2 ([#377](https://github.com/selectel/terraform-provider-selectel/pull/377))

## 7.5.3 (February 2, 2026)

IMPROVEMENTS:

* Update documentation for Private DNS resources ([#375](https://github.com/selectel/terraform-provider-selectel/pull/375))
  
## 7.5.2 (January 31, 2026)

IMPROVEMENTS:

* Update Go version (1.23 -> 1.24) ([#374](https://github.com/selectel/terraform-provider-selectel/pull/374))

## 7.5.1 (January 29, 2026)

IMPROVEMENTS:

* Update documentation for Global Router resources ([#372](https://github.com/selectel/terraform-provider-selectel/pull/372))

## 7.5.0 (January 28, 2026)

FEATURES:
* Add new volume types for MKS node group ([#365](https://github.com/selectel/terraform-provider-selectel/pull/365)):
  * volume_gigabytes_universal2
  * volume_gigabytes_basicssd

IMPROVEMENTS:

* Update documentation for DBaaS resources ([#368](https://github.com/selectel/terraform-provider-selectel/pull/368))

## 7.4.1 (January 14, 2026)

IMPROVEMENTS:

Fix private dns documentation ([#370](https://github.com/selectel/terraform-provider-selectel/pull/370))

## 7.4.0 (January 12, 2026)

FEATURES:

* Add `selectel_private_dns_service_v1`, `selectel_private_dns_zone_v1` resources ([#367](https://github.com/selectel/terraform-provider-selectel/pull/367))
* Add documentation for datasources and resource above ([#367](https://github.com/selectel/terraform-provider-selectel/pull/367))
* Add Cloud Private DNS API SDK — [private-dns-go](https://github.com/selectel/private-dns-go) ([#367](https://github.com/selectel/terraform-provider-selectel/pull/367))

## 7.3.0 (December 25, 2025)

FEATURES:

* Add `selectel_global_router_quota_v1`, `selectel_global_router_service_v1`, `selectel_global_router_zone_group_v1`, `selectel_global_router_zone_v1` datasources ([#366](https://github.com/selectel/terraform-provider-selectel/pull/366))
* Add `selectel_global_router_vpc_network_v1`, `selectel_global_router_vpc_subnet_v1`, `selectel_global_router_dedicated_network_v1`, `selectel_global_router_dedicated_subnet_v1`, `selectel_global_router_router_v1`, `selectel_global_router_static_route_v1` resources ([#366](https://github.com/selectel/terraform-provider-selectel/pull/366))
* Add documentation for datasources and resources above ([#366](https://github.com/selectel/terraform-provider-selectel/pull/366))
* Add Global router API SDK — [globalrouter-go](https://github.com/selectel/globalrouter-go) ([#366](https://github.com/selectel/terraform-provider-selectel/pull/366))

## 7.2.0 (November 18, 2025)

FEATURES:

* Add `selectel_cloudbackup_plan_v2`, `selectel_cloudbackup_checkpoint_v2` datasources ([#350](https://github.com/selectel/terraform-provider-selectel/pull/350))
* Add `selectel_cloudbackup_plan_v2` resource ([#350](https://github.com/selectel/terraform-provider-selectel/pull/350))
* Add documentation for datasources and resource above ([#350](https://github.com/selectel/terraform-provider-selectel/pull/350))
* Add Cloud Backup API SDK — [cloudbackup-go](https://github.com/selectel/cloudbackup-go) ([#350](https://github.com/selectel/terraform-provider-selectel/pull/350))

IMPROVEMENTS:

* Bump `golangci-lint` to v2.1.6 ([#350](https://github.com/selectel/terraform-provider-selectel/pull/350))

## 6.9.0 (October 17, 2025)

FEATURES:

* Added supporting security groups ([#346](https://github.com/selectel/terraform-provider-selectel/pull/346))

IMPROVEMENTS:

* Update documentation for dbaas datastores ([#346](https://github.com/selectel/terraform-provider-selectel/pull/346))

## 6.8.0 (October 6, 2025)

FEATURES:

* Add selectel_craas_token_v2 resource ([#343](https://github.com/selectel/terraform-provider-selectel/pull/343))
* Add documentation for selectel_craas_token_v2 resource ([#343](https://github.com/selectel/terraform-provider-selectel/pull/343))

IMPROVEMENTS:

* Bump `craas-go` to v0.4.1 ([#343](https://github.com/selectel/terraform-provider-selectel/pull/343))

## 6.7.0 (September 4, 2025)

FEATURES:

* Add new field `logs` for all datastores in DBaaS ([#344](https://github.com/selectel/terraform-provider-selectel/pull/344))

BUG FIXES:

* Fix updating datastore `connections` after change `node_count` field ([#344](https://github.com/selectel/terraform-provider-selectel/pull/344))
* Fix `selectel_dbaas_prometheus_metric_token_v1` reading ([#344](https://github.com/selectel/terraform-provider-selectel/pull/344))

IMPROVEMENTS:

* Update documentation for dbaas datastores ([#344](https://github.com/selectel/terraform-provider-selectel/pull/344))

## 6.6.0 (July 8, 2025)

FEATURES:

* Support dbaas flavor disktype to create and resize cluster with local and network-ultra disk type ([#340](https://github.com/selectel/terraform-provider-selectel/pull/340))

BUG FIXES:

* Fix datastore resize to change flavor to flavor_id or the other way ([#340](https://github.com/selectel/terraform-provider-selectel/pull/340))

IMPROVEMENTS:

* Update documentation for dbaas datastores ([#340](https://github.com/selectel/terraform-provider-selectel/pull/340))

## 6.5.0 (June 5, 2025)

FEATURES:

* Add `ca_certs` to `oidc` in Managed Kubernetes ([#337](https://github.com/selectel/terraform-provider-selectel/pull/337))

BUG FIXES:

* Fix updating `oidc` in Managed Kubernetes: cluster state does not change when it is not necessary ([#337](https://github.com/selectel/terraform-provider-selectel/pull/337))

IMPROVEMENTS:

* Bump `mks-go` to v0.20.0 ([#337](https://github.com/selectel/terraform-provider-selectel/pull/337))
* Bump `golang.org/x/net` to v0.38.0 ([#337](https://github.com/selectel/terraform-provider-selectel/pull/337))

## 6.4.1 (May 6, 2025)

BUG FIXES:

* Request only the specified disk quota for mks nodegroup ([#338](https://github.com/selectel/terraform-provider-selectel/pull/338))

IMPROVEMENTS:

* Update documentation for subnet ([#336](https://github.com/selectel/terraform-provider-selectel/pull/336))
* Update documentation for mks nodegroup ([#334](https://github.com/selectel/terraform-provider-selectel/pull/334))

## 6.4.0 (March 24, 2025)

FEATURES:

* Get endpoint for DNSv2 client from keystone catalog ([#333](https://github.com/selectel/terraform-provider-selectel/pull/333))
* Add full support statuses of MKS nodegroup ([#331](https://github.com/selectel/terraform-provider-selectel/pull/331))

BUG FIXES:

* Fix validation of MKS nodegroup autoscaling params ([#329](https://github.com/selectel/terraform-provider-selectel/pull/329))

## 6.3.0 (March 12, 2025)

BUG FIXES:

* Added filters to `quotas.GetProjectQuotas` calls to avoid errors ([#330](https://github.com/selectel/terraform-provider-selectel/pull/330))

## 6.2.0 (February 24, 2025)

FEATURES:

* Added new field `status` at `selectel_mks_nodegroup_v1` ([#327](https://github.com/selectel/terraform-provider-selectel/pull/327))

BUG FIXES:

* Fixed wrong behavior causing cluster creation failed due to conflict of values `zonal` and `enable_patch_version_auto_upgrade` ([#326](https://github.com/selectel/terraform-provider-selectel/pull/326))

BREAKING CHANGES:

* Due to API changes, older versions of the provider will incorrectly display node group resizing as instant, even though the operation is still in progress. The latest version correctly reflects the actual state of the resize process.

## 6.1.1 (January 28, 2025)

BUG FIXES:

* Fixed creating nodegroup after changes ([#324](https://github.com/selectel/terraform-provider-selectel/pull/324))

## 6.1.0 (January 16, 2025)

FEATURES:

* Added `oidc` argument to `selectel_mks_cluster_v1` resource ([#318](https://github.com/selectel/terraform-provider-selectel/pull/318))

IMPROVEMENTS:

* Added OIDC options to docs ([#318](https://github.com/selectel/terraform-provider-selectel/pull/318))
* Removed unsupported SGX nodegroup type from docs ([#318](https://github.com/selectel/terraform-provider-selectel/pull/318))
* Bump golang.org/x/crypto to v0.31.0 ([#320](https://github.com/selectel/terraform-provider-selectel/pull/320))
* Bump golang.org/x/net to v0.33.0 ([#318](https://github.com/selectel/terraform-provider-selectel/pull/318))
* Bump github.com/selectel/mks-go to v0.18.0 ([#318](https://github.com/selectel/terraform-provider-selectel/pull/318))

BUG FIXES:

* Fixed validation of autoscale_min_nodes MKS parameter ([#320](https://github.com/selectel/terraform-provider-selectel/pull/320))

## 6.0.1 (December 2, 2024)

IMPROVEMENTS:

* Removed deprecated resources from docs ([#316](https://github.com/selectel/terraform-provider-selectel/pull/316)):
  * `selectel_vpc_role_v2`
  * `selectel_vpc_user_v2`

## 6.0.0 (December 2, 2024)

BREAKING CHANGES:

* Configuration parameters `auth_region` and `auth_url` are made mandatory
  for the provider configuration ([#313](https://github.com/selectel/terraform-provider-selectel/pull/313))
* Renamed environment variables for resources:
  * `SEL_PROJECT_ID` -> `INFRA_PROJECT_ID`
  * `SEL_REGION` -> `INFRA_REGION`
* Removed deprecated resources ([#313](https://github.com/selectel/terraform-provider-selectel/pull/313)):
  * `selectel_vpc_role_v2`
  * `selectel_vpc_token_v2`
  * `selectel_vpc_user_v2`
  * `selectel_vpc_vrrp_subnet_v2`
  * `selectel_vpc_crossregion_subnet_v2`

IMPROVEMENTS:

* Added migration guide to upgrade to new major v6 version ([#313](https://github.com/selectel/terraform-provider-selectel/pull/313))
* Updated docs ([#313](https://github.com/selectel/terraform-provider-selectel/pull/313))

## 5.5.0 (December 2, 2024)

FEATURES:

* Added `enable_audit_logs` argument to `selectel_mks_cluster_v1` resource
* Added the preemptible argument to the `selectel_mks_nodegroup_v1` resource.
* Upgraded the `mks-go` dependency to version v0.17.0.

IMPROVEMENTS:

* Added `enable_audit_logs` option to docs
* Fixed semgrep configuration
* Fixed documentation for the `selectel_mks_kubeconfig_v1` data source.
* Updated documentation to include the preemptible option.

## 5.4.0 (September 09, 2024)

IMPROVEMENTS:

* Added default value for `backup_retention_days` field ([#297](https://github.com/selectel/terraform-provider-selectel/pull/297))
* Updated docs for `mks_nodegroup_v1` and `mks_cluster_v1` resources ([#295](https://github.com/selectel/terraform-provider-selectel/pull/295))
* Updated Go version to `1.22` ([#298](https://github.com/selectel/terraform-provider-selectel/pull/298))

## 5.3.0 (August 13, 2024)

FEATURES:

* __New Resource:__ `selectel_dbaas_firewall_v1` ([#278](https://github.com/selectel/terraform-provider-selectel/pull/278))
* __Schema Updates:__ Deprecate `firewall` argument for the `selectel_dbaas_datastore_v1` resource ([#278](https://github.com/selectel/terraform-provider-selectel/pull/278))

## 5.2.0 (August 8, 2024)

FEATURES:

* Schema updates for the resource `selectel_mks_nodegroup_v1`  ([#285](https://github.com/selectel/terraform-provider-selectel/pull/285))
* Added `selectel_iam_saml_federation_v1` resource ([#286](https://github.com/selectel/terraform-provider-selectel/pull/286))
* Added `selectel_iam_saml_federation_certificate_v1` resource ([#286](https://github.com/selectel/terraform-provider-selectel/pull/286))
* Added `selectel_iam_group_v1` resource ([#283](https://github.com/selectel/terraform-provider-selectel/pull/283))
* Added `selectel_iam_group_membership_v1` resource ([#283](https://github.com/selectel/terraform-provider-selectel/pull/283))

IMPROVEMENTS:

* Docs updates for `selectel_secretsmanager_certificate_v1` resource ([#284](https://github.com/selectel/terraform-provider-selectel/pull/284))
* Docs updates for `selectel_dbaas_*` resource ([#282](https://github.com/selectel/terraform-provider-selectel/pull/282))
* Bump github.com/hashicorp/go-retryablehttp from 0.6.6 to 0.7.7 ([#280](https://github.com/selectel/terraform-provider-selectel/pull/280))

## 5.1.1 (May 21, 2024)

IMPROVEMENTS:

* Fixed schema for `schema_selectel_dbaas_postgresql_database_v1` ([#276](https://github.com/selectel/terraform-provider-selectel/pull/276))

## 5.1.0 (May 16, 2024)

IMPROVEMENTS:

* Updated docs for the resource `selectel_iam_s3_credentials_v1` ([#272](https://github.com/selectel/terraform-provider-selectel/pull/272))
* Updated docs for the resource `selectel_mks_nodegroup_v1` ([#275](https://github.com/selectel/terraform-provider-selectel/pull/275))
* Code refactoring for `selectel_dbaas_*` resources ([#251](https://github.com/selectel/terraform-provider-selectel/pull/251))
* Schema updates for `selectel_dbaas_postgresql_database_v1` resource ([#260](https://github.com/selectel/terraform-provider-selectel/pull/260))

## 5.0.2 (April 23, 2024)

IMPROVEMENTS:

* Fixed bug that prevent using flavors for `selectel_mks_nodegroup creation` ([#273](https://github.com/selectel/terraform-provider-selectel/issues/273))

## 5.0.1 (April 19, 2024)

IMPROVEMENTS:

* Update docs for IAM resources ([#259](https://github.com/selectel/terraform-provider-selectel/pull/259))

## 5.0.0 (April 17, 2024)

IMPROVEMENTS:

* Bump google.golang.org/protobuf from 1.30.0 to 1.33.0 ([#259](https://github.com/selectel/terraform-provider-selectel/pull/259))

FEATURES:

* Added selectel_iam_user_v1 resource ([#258](https://github.com/selectel/terraform-provider-selectel/pull/258))
* Added selectel_iam_serviceuser_v1 resource ([#258](https://github.com/selectel/terraform-provider-selectel/pull/258))
* Added selectel_iam_s3_credentials_v1 resource ([#258](https://github.com/selectel/terraform-provider-selectel/pull/258))
* Added selectel_secretsmanager_secret_v1 resource ([#264](https://github.com/selectel/terraform-provider-selectel/pull/264))
* Added selectel_secretsmanager_certificate_v1 resource ([#264](https://github.com/selectel/terraform-provider-selectel/pull/264))

DEPRECATED:

* Deprecated selectel_vpc_user_v2 resource ([#258](https://github.com/selectel/terraform-provider-selectel/pull/258))
* Deprecated selectel_vpc_role_v2 resource ([#258](https://github.com/selectel/terraform-provider-selectel/pull/258))

## 4.2.0 (April 17, 2024)

IMPROVEMENTS:

* Added NS RRSet example in docs ([#262](https://github.com/selectel/terraform-provider-selectel/pull/262))

FEATURES:

* Added datasources rrset and zone for domains_v2 with docs ([#266](https://github.com/selectel/terraform-provider-selectel/pull/266))
* Add 'floating_ips' to datastore ([#253](https://github.com/selectel/terraform-provider-selectel/pull/253))

## 4.1.1 (March 25, 2024)

IMPROVEMENTS:

* Fixed DBaaS documentation ([#252](https://github.com/selectel/terraform-provider-selectel/pull/252))
* Added `user_data` argument to `selectel_mks_nodegroup_v1` resource ([#255](https://github.com/selectel/terraform-provider-selectel/pull/255))
* Updated Go version to `1.21` ([#257](https://github.com/selectel/terraform-provider-selectel/pull/257))
* Updated `golangci-lint` in CI to `v1.56.2` ([#257](https://github.com/selectel/terraform-provider-selectel/pull/257))

## 4.1.0 (February 26, 2024)

FEATURES:

* Added entities for work with DNS v2 API ([#249](https://github.com/selectel/terraform-provider-selectel/pull/249))

IMPROVEMENTS:

* Fix extensions for kafka resource docs ([#250](https://github.com/selectel/terraform-provider-selectel/pull/250))

## 4.0.3 (February 6, 2024)

FEATURES:

* Add kafka support ([#248](https://github.com/selectel/terraform-provider-selectel/pull/248))

## 4.0.2 (December 21, 2023)

IMPROVEMENTS:

* Add auth_region optional parameter ([#244](https://github.com/selectel/terraform-provider-selectel/pull/244))
* Bump google.golang.org/grpc from 1.53.0 to 1.56.3 by @dependabot in ([#242](https://github.com/selectel/terraform-provider-selectel/pull/242))
* Bump golang.org/x/net from 0.7.0 to 0.17.0 by @dependabot in ([#240](https://github.com/selectel/terraform-provider-selectel/pull/240))

## 4.0.1 (October 3, 2023)

IMPROVEMENTS:

* Update docs to upgrade to new major v4 version ([#239](https://github.com/selectel/terraform-provider-selectel/pull/239))

## 4.0.0 (September 27, 2023)

FEATURES:

* Added new authorization method via keystone users instead of x-token ([#236](https://github.com/selectel/terraform-provider-selectel/pull/236))
* Move service discovery to Keystone instead hardcode ([#236](https://github.com/selectel/terraform-provider-selectel/pull/236))

IMPROVEMENTS:

* Deprecate `selectel_vpc_token_v2` ([#236](https://github.com/selectel/terraform-provider-selectel/pull/236))
* Updated the provider documentation with new auth type ([#238](https://github.com/selectel/terraform-provider-selectel/pull/238))
* Added backup retention days parameter to DBaaS datastore resources ([#231](https://github.com/selectel/terraform-provider-selectel/pull/231))
* Enforced password strength constraint for the `selectel_vpc_user_v2` resource ([#209](https://github.com/selectel/terraform-provider-selectel/pull/209))
* Updated the provider documentation ([#237](https://github.com/selectel/terraform-provider-selectel/pull/237))

## 3.11.0 (June 30, 2023)

FEATURES:

* __New Resource:__ `selectel_dbaas_postgresql_logical_replication_slot_v1` ([#214](https://github.com/selectel/terraform-provider-selectel/issues/214))
* __New Resource:__ `selectel_craas_token_v1` ([#218](https://github.com/selectel/terraform-provider-selectel/issues/218))
* __New Resource:__ `selectel_craas_registry_v1` ([#218](https://github.com/selectel/terraform-provider-selectel/issues/218))

IMPROVEMENTS:

* Added `mysql_native` datastore type for the `selectel_dbaas_mysql_datastore_v1` resource ([#213](https://github.com/selectel/terraform-provider-selectel/pull/213))
* Updated `dbaas-go` dependency to `v0.8.0` ([#214](https://github.com/selectel/terraform-provider-selectel/issues/214))

## 3.10.0 (June 8, 2023)

IMPROVEMENTS:

* Updated Go version to `1.20` ([#222](https://github.com/selectel/terraform-provider-selectel/issues/222))
* Updated `golangci-lint` in CI to `v1.55.1` ([#222](https://github.com/selectel/terraform-provider-selectel/issues/222))
* Updated `terraform-plugin-sdk` to `v2.24.1` ([#220](https://github.com/selectel/terraform-provider-selectel/issues/220))
* Removed `nl-1` region ([#226](https://github.com/selectel/terraform-provider-selectel/pull/226))

BUG FIXES:

* Fixed an issue with failing creation of the `selectel_vpc_project_v2` resource with specified quotas ([#227](https://github.com/selectel/terraform-provider-selectel/pull/227))

## 3.9.1 (February 8, 2023)

IMPROVEMENTS:

* Updated quotas usage with new quotas schema for the `selectel_vpc_project_v2` resource ([#216](https://github.com/selectel/terraform-provider-selectel/pull/216))
* Updated `go-selvpcclient` to `v2.1.0` ([#216](https://github.com/selectel/terraform-provider-selectel/pull/216))
* Added `uz-1` region for DBaaS ([#217](https://github.com/selectel/terraform-provider-selectel/pull/217))

## 3.9.0 (November 17, 2022)

FEATURES:

* __New Resource:__ `selectel_dbaas_postgresql_datastore_v1` ([#206](https://github.com/selectel/terraform-provider-selectel/pull/206))
* __New Resource:__ `selectel_dbaas_mysql_datastore_v1` ([#206](https://github.com/selectel/terraform-provider-selectel/pull/206))
* __New Resource:__ `selectel_dbaas_redis_datastore_v1` ([#206](https://github.com/selectel/terraform-provider-selectel/pull/206))
* __New Resource:__ `selectel_dbaas_postgresql_database_v1` ([#206](https://github.com/selectel/terraform-provider-selectel/pull/206))
* __New Resource:__ `selectel_dbaas_mysql_database_v1` ([#206](https://github.com/selectel/terraform-provider-selectel/pull/206))
* __New Resource:__ `selectel_dbaas_postgresql_extension_v1` ([#206](https://github.com/selectel/terraform-provider-selectel/pull/206))

IMPROVEMENTS:

* Added support for ALIAS, CAA and SSHFP DNS records to `selectel_domains_record_v1` resource ([#210](https://github.com/selectel/terraform-provider-selectel/issues/210))

DEPRECATED:

* `selectel_dbaas_datastore_v1` resource marked as deprecated and is going to be removed ([#206](https://github.com/selectel/terraform-provider-selectel/pull/206))
* `selectel_dbaas_database_v1` resource marked as deprecated and is going to be removed ([#206](https://github.com/selectel/terraform-provider-selectel/pull/206))
* `selectel_dbaas_extension_v1` resource marked as deprecated and is going to be removed ([#206](https://github.com/selectel/terraform-provider-selectel/pull/206))

## 3.8.5 (October 14, 2022)

IMPROVEMENTS:

* Added `nodegroup_type` attribute to `selectel_mks_nodegroup_v1` resource ([#202](https://github.com/selectel/terraform-provider-selectel/issues/202))
* Added handling for private kube API clusters to `selectel_mks_cluster_v1` resource ([#204](https://github.com/selectel/terraform-provider-selectel/pull/204))

DEPRECATED:

* Removed `selectel_vpc_vrrp_subnet_v2` resource because it has been deprecated in the Selectel VPC V2 API ([#199](https://github.com/selectel/terraform-provider-selectel/pull/199))

## 3.8.4 (May 18, 2022)

IMPROVEMENTS:

* Added new region `nl-1` for MKS ([#197](https://github.com/selectel/terraform-provider-selectel/pull/197))

## 3.8.3 (May 16, 2022)

IMPROVEMENTS:

* Added quotas check for `selectel_mks_cluster_v1` and `selectel_mks_nodegroup_v1` resources ([#195](https://github.com/selectel/terraform-provider-selectel/pull/195))

## 3.8.2 (May 6, 2022)

IMPROVEMENTS:

* Added ability to upgrade unsupported kubernetes versions for the `selectel_mks_cluster_v1` resource ([#193](https://github.com/selectel/terraform-provider-selectel/issues/193))

## 3.8.1 (April 15, 2022)

IMPROVEMENTS:

* Added `taints` update support for the `selectel_mks_nodegroup_v1` resource ([#189](https://github.com/selectel/terraform-provider-selectel/issues/189))
* Updated `dbaas-go` dependency to `v0.5.0` ([#188](https://github.com/selectel/terraform-provider-selectel/pull/188))
* Updated `golangci-lint` in CI to `v1.44.0` ([#192](https://github.com/selectel/terraform-provider-selectel/pull/192))

## 3.8.0 (January 27, 2022)

FEATURES:

* __New Data Source:__ `selectel_mks_kubeconfig_v1` ([#145](https://github.com/selectel/terraform-provider-selectel/issues/145))
* __New Data Source:__ `selectel_mks_feature_gates_v1` ([#166](https://github.com/selectel/terraform-provider-selectel/issues/166))
* __New Data Source:__ `selectel_mks_admission_controllers_v1` ([#166](https://github.com/selectel/terraform-provider-selectel/issues/166))
* __New Data Source:__ `selectel_mks_kube_versions_v1` ([#183](https://github.com/selectel/terraform-provider-selectel/issues/183))

IMPROVEMENTS:

* Updated `terraform-plugin-sdk` to `v2.10.1` ([#181](https://github.com/selectel/terraform-provider-selectel/pull/181))
* Added support for `uz-1` region for the `selectel_mks_cluster_v1` resource ([#182](https://github.com/selectel/terraform-provider-selectel/pull/182))
* Added useful links to the documentation ([#186](https://github.com/selectel/terraform-provider-selectel/pull/186))
* Updated Go version to `1.17` ([#187](https://github.com/selectel/terraform-provider-selectel/pull/187))

## 3.7.1 (November 26, 2021)

IMPROVEMENTS:

* Added `redis_password` argument for the `selectel_dbaas_datastore_v1` resource ([#173](https://github.com/selectel/terraform-provider-selectel/issues/173))
* Added `datastore_type_ids` attribute for the `selectel_dbaas_flavor_v1` data source ([#173](https://github.com/selectel/terraform-provider-selectel/issues/173))

## 3.7.0 (October 1, 2021)

FEATURES:

* __New Resource:__ `selectel_dbaas_prometheus_metric_token_v1` ([#170](https://github.com/terraform-providers/terraform-provider-selectel/issues/170))
* __New Data Source:__ `selectel_dbaas_configuration_parameter_v1` ([#162](https://github.com/selectel/terraform-provider-selectel/issues/162))
* __New Data Source:__ `selectel_dbaas_prometheus_metric_token_v1` ([#170](https://github.com/selectel/terraform-provider-selectel/issues/170))

IMPROVEMENTS:

* Fixed docs for DBaaS data sources ([#160](https://github.com/selectel/terraform-provider-selectel/pull/160))
* Updated Go version to `1.16` ([#164](https://github.com/selectel/terraform-provider-selectel/pull/164))
* Added `config` argument for the `selectel_dbaas_datastore_v1` resource ([#162](https://github.com/selectel/terraform-provider-selectel/issues/162))
* Added autoscaling support for the `selectel_mks_nodegroup_v1` resource ([#165](https://github.com/selectel/terraform-provider-selectel/issues/165))

## 3.6.2 (June 11, 2021)

IMPROVEMENTS:

* Change `connection` attribute type from TypeSet to TypeMap for the `selectel_dbaas_datastore_v1` resource ([#159](https://github.com/selectel/terraform-provider-selectel/pull/159))

## 3.6.1 (June 08, 2021)

IMPROVEMENTS:

* Add `filter` argument for the `selectel_dbaas_flavor_v1` data source ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))
* Add `connections` attribute for the `selectel_dbaas_datastore_v1` resource ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))

## 3.6.0 (June 03, 2021)

FEATURES:

* __New Resource:__ `selectel_dbaas_datastore_v1` ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))
* __New Resource:__ `selectel_dbaas_user_v1` ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))
* __New Resource:__ `selectel_dbaas_database_v1` ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))
* __New Resource:__ `selectel_dbaas_grant_v1` ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))
* __New Resource:__ `selectel_dbaas_extension_v1` ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))
* __New Data Source:__ `selectel_dbaas_datastore_type_v1` ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))
* __New Data Source:__ `selectel_dbaas_available_extension_v1` ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))
* __New Data Source:__ `selectel_dbaas_flavor_v1` ([#150](https://github.com/selectel/terraform-provider-selectel/issues/150))

IMPROVEMENTS:

* Updated Go version to `1.15` ([#148](https://github.com/selectel/terraform-provider-selectel/pull/148))
* Updated Terraform SDK to `v2.6.1` ([#149](https://github.com/selectel/terraform-provider-selectel/pull/149))

BUG FIXES:

* Fixed an issue with failing MKS acceptance tests when cluster maintenance could start during the tests ([#146](https://github.com/selectel/terraform-provider-selectel/issues/146))

## 3.5.0 (November 19, 2020)

FEATURES:

* __New Data Source:__ `selectel_domains_domain_v1` ([#128](https://github.com/selectel/terraform-provider-selectel/issues/128))

IMPROVEMENTS:

* Added `taints` argument for the `selectel_mks_nodegroup_v1` resource ([#130](https://github.com/selectel/terraform-provider-selectel/issues/130))
* Allowed using `ru-9` region as `region` argument for the `selectel_mks_cluster_v1` resource ([#141](https://github.com/selectel/terraform-provider-selectel/pull/141))
* Updated `domains-go` dependency to `v0.3.0` ([#142](https://github.com/selectel/terraform-provider-selectel/pull/142))

## 3.4.0 (August 28, 2020)

IMPROVEMENTS:

* Added `enable_pod_security_policy` argument for the `selectel_mks_cluster_v1` resource ([#115](https://github.com/selectel/terraform-provider-selectel/pull/115))
* Added `zonal` argument for the `selectel_mks_cluster_v1` resource ([#125](https://github.com/selectel/terraform-provider-selectel/pull/125))
* Upgraded Terraform SDK to `v2.0.1` ([#129](https://github.com/selectel/terraform-provider-selectel/pull/129))

## 3.3.3 (August 20, 2020)

IMPROVEMENTS:

* Updated Go version to `1.14.7` ([#117](https://github.com/selectel/terraform-provider-selectel/pull/117))
* Updated `golangci-lint` in CI to `v1.30.0` ([#118](https://github.com/selectel/terraform-provider-selectel/pull/118))
* Updated `go-selvpcclient` in CI to `v1.12.0` ([#118](https://github.com/selectel/terraform-provider-selectel/pull/118))

## 3.3.2 (July 13, 2020)

BUG FIXES:

* Fixed an issue when an emtpy value in the `quotas.resource_quotas.zone` argument of the `selectel_vpc_project_v2` resource caused Resell V2 API errors ([#111](https://github.com/terraform-providers/terraform-provider-selectel/issues/111))

## 3.3.1 (June 25, 2020)

BUG FIXES:

* Fixed an issue when the `selectel_mks_cluster_v1` resource was recreated on every Terraform run because of upper case usage in the `name` argument ([#103](https://github.com/terraform-providers/terraform-provider-selectel/issues/103))
* Fixed an issue when the `selectel_vpc_keypair_v2` resource was recreated on every Terraform run because the `regions` argument was computed from API responses ([#104](https://github.com/terraform-providers/terraform-provider-selectel/issues/104))
* Fixed unreadable error output for `selectel_mks_nodegroup_v1` resource creation failures ([#100](https://github.com/terraform-providers/terraform-provider-selectel/issues/100))
* Fixed an issue when an emtpy value in the `quotas.resource_quotas.region` argument of the `selectel_vpc_project_v2` resource caused Resell V2 API errors ([#107](https://github.com/terraform-providers/terraform-provider-selectel/issues/107))

## 3.3.0 (May 26, 2020)

FEATURES:

* __New Resource:__ `selectel_domains_domain_v1` ([#86](https://github.com/terraform-providers/terraform-provider-selectel/issues/86))
* __New Resource:__ `selectel_domains_record_v1` ([#91](https://github.com/terraform-providers/terraform-provider-selectel/issues/91))

IMPROVEMENTS:

* Added `labels` argument for `selectel_mks_nodegroup_v1` resource ([#88](https://github.com/terraform-providers/terraform-provider-selectel/issues/88))
* Added support to upgrade a minor version of Kubernetes cluster for `selectel_mks_cluster_v1` resource ([#93](https://github.com/terraform-providers/terraform-provider-selectel/issues/93))
* Tuned default timeouts for `selectel_mks_cluster_v1`, `selectel_mks_nodegroup_v1` resources ([#95](https://github.com/terraform-providers/terraform-provider-selectel/issues/95))
* Added retryable HTTP client to use with Selectel Domains API V1 client to make provider more resilient to 5xx errors ([#98](https://github.com/terraform-providers/terraform-provider-selectel/issues/98))
* Updated `terraform-plugin-sdk` to `v1.13.0` ([#96](https://github.com/terraform-providers/terraform-provider-selectel/issues/96))

BUG FIXES:

* Fixed an issue when `selectel_mks_cluster_v1` resource tried to downgrade its `kube_version` in case it was automatically upgraded in the MKS backend ([#85](https://github.com/terraform-providers/terraform-provider-selectel/issues/85))
* Fixed an issue when `nodes_count` attribute of `selectel_mks_nodegroup_v1` resource couldn't be imported ([#89](https://github.com/terraform-providers/terraform-provider-selectel/issues/89))

## 3.2.0 (April 29, 2020)

FEATURES:

* __New Resource:__ `selectel_mks_cluster_v1` ([#79](https://github.com/terraform-providers/terraform-provider-selectel/issues/79))
* __New Resource:__ `selectel_mks_nodegroup_v1` ([#80](https://github.com/terraform-providers/terraform-provider-selectel/issues/80))

IMPROVEMENTS:

* Updated Go version to `1.14.2` ([#83](https://github.com/terraform-providers/terraform-provider-selectel/issues/83))
* Updated `terraform-plugin-sdk` to `v1.10.0` ([#83](https://github.com/terraform-providers/terraform-provider-selectel/issues/83))
* Updated `golangci-lint` in CI to `v1.25.1` ([#83](https://github.com/terraform-providers/terraform-provider-selectel/issues/83))

## 3.1.0 (March 11, 2020)

IMPROVEMENTS:

* Added `network_id`, `subnet_id`, `port_id` attributes into `selectel_vpc_license_v2` resource ([#78](https://github.com/terraform-providers/terraform-provider-selectel/issues/78))
* Updated `terraform-plugin-sdk` to `v1.7.0` ([#76](https://github.com/terraform-providers/terraform-provider-selectel/issues/76))
* Updated `golangci-lint` in CI to `v1.23.8` ([#77](https://github.com/terraform-providers/terraform-provider-selectel/issues/77))

## 3.0.0 (September 26, 2019)

BREAKING CHANGES:

* Removed `selectel_vpc_crossregion_subnet_v2` resource because it has been deprecated in the Selectel VPC V2 API ([#69](https://github.com/terraform-providers/terraform-provider-selectel/issues/69))

IMPROVEMENTS:

* Added ability to revoke tokens in API while deleting `selectel_vpc_project_v2` resource ([#66](https://github.com/terraform-providers/terraform-provider-selectel/issues/66))
* Added ability to import `selectel_vpc_user_v2` resource ([#65](https://github.com/terraform-providers/terraform-provider-selectel/issues/65))
* Added extended error messages to all resources ([#73](https://github.com/terraform-providers/terraform-provider-selectel/issues/73))
* Migrated from Terraform in-tree `helper/*` SDK to the separate `terraform-plugin-sdk` v1.0.0 ([#72](https://github.com/terraform-providers/terraform-provider-selectel/issues/72))

BUG FIXES:

* Fixed an issue where checks for 404 errors could cause panics ([#73](https://github.com/terraform-providers/terraform-provider-selectel/issues/73))

## 2.3.0 (July 09, 2019)

BUG FIXES:

* Fixed an issue with `selectel_vpc_project_v2` when `quotas` argument has been updated incorrectly ([#64](https://github.com/terraform-providers/terraform-provider-selectel/issues/64))

IMPROVEMENTS:

* Updated Terraform SDK to `v1.12.2` from `v1.12.0` ([#61](https://github.com/terraform-providers/terraform-provider-selectel/issues/61))
* Updated `golangci-lint` in CI to `v1.17.1` ([#63](https://github.com/terraform-providers/terraform-provider-selectel/issues/63))
* Fixed Terraform and Go versions in documentation ([#63](https://github.com/terraform-providers/terraform-provider-selectel/issues/63))

## 2.2.0 (May 23, 2019)

IMPROVEMENTS:

* Updated Terraform SDK to `v1.12.0` from `v1.12.0-beta1` ([#58](https://github.com/terraform-providers/terraform-provider-selectel/issues/58))
* Updated `golangci-lint` in CI to `v1.16.0` ([#55](https://github.com/terraform-providers/terraform-provider-selectel/issues/55))

## 2.1.0 (March 14, 2019)

BUG FIXES:

* Fixed an issue with empty `project_id` argument of the `selectel_vpc_crossregion_subnet_v2` resource ([#52](https://github.com/terraform-providers/terraform-provider-selectel/issues/52))

IMPROVEMENTS:

* Migrated to Go Modules ([#47](https://github.com/terraform-providers/terraform-provider-selectel/issues/47))
* Updated Terraform SDK to `v1.12.0-beta1` ([#51](https://github.com/terraform-providers/terraform-provider-selectel/issues/51))
* Updated `golangci-lint` in CI to `v1.15.0` ([#54](https://github.com/terraform-providers/terraform-provider-selectel/issues/54))

## 2.0.0 (February 04, 2019)

BREAKING CHANGES:

* All `selvpc_resell_*` resources were renamed to `selectel_vpc_*` resources ([#45](https://github.com/terraform-providers/terraform-provider-selectel/issues/45))

FEATURES:

* __New Resource:__ `selectel_vpc_crossregion_subnet_v2` ([#43](https://github.com/terraform-providers/terraform-provider-selectel/issues/43))

BUG FIXES:

* Fixed VPC V2 Token Account acceptance test ([#41](https://github.com/terraform-providers/terraform-provider-selectel/issues/41))

## 1.1.0 (January 08, 2019)

FEATURES:

* __New Resource:__ `selvpc_resell_keypair_v2` ([#29](https://github.com/terraform-providers/terraform-provider-selectel/issues/29))
* __New Resource:__ `selvpc_resell_vrrp_subnet_v2` ([#35](https://github.com/terraform-providers/terraform-provider-selectel/issues/35))

IMPROVEMENTS:

* Added tuned HTTP client to prevent errors when making call to the Resell API ([#30](https://github.com/terraform-providers/terraform-provider-selectel/issues/30))
* Added the same format for all debug messages ([#32](https://github.com/terraform-providers/terraform-provider-selectel/issues/32))
* Remove the `type` argument of the `selvpc_resell_subnet_v2` from the documentation as it doesn't exist ([#36](https://github.com/terraform-providers/terraform-provider-selectel/issues/36))
* Updated Go-selvpcclient dependency to `v1.6.0` ([#33](https://github.com/terraform-providers/terraform-provider-selectel/issues/33))
* Used `v1.11.x` Go version in Travis CI ([#40](https://github.com/terraform-providers/terraform-provider-selectel/issues/40))
* Updated GolangCI-Lint in Travis CI to `v1.12.5` ([#37](https://github.com/terraform-providers/terraform-provider-selectel/issues/37))

## 1.0.0 (December 19, 2018)

FEATURES:

* __New Resource:__ `selvpc_resell_role_v2` ([#4](https://github.com/terraform-providers/terraform-provider-selectel/issues/4))
* __New Resource:__ `selvpc_resell_subnet_v2` ([#1](https://github.com/terraform-providers/terraform-provider-selectel/issues/1))
* __New Resource:__ `selvpc_resell_token_v2` ([#2](https://github.com/terraform-providers/terraform-provider-selectel/issues/2))
* __New Resource:__ `selvpc_resell_user_v2` ([#3](https://github.com/terraform-providers/terraform-provider-selectel/issues/3))

IMPROVEMENTS:

* Updated `Building The Provider` and `Using the provider` sections in the Readme ([#6](https://github.com/terraform-providers/terraform-provider-selectel/issues/6))
* Added `GolangCI-Lint` in the `TravisCI`, removed separated linters scripts and cleaned up `GNUmakefile` ([#12](https://github.com/terraform-providers/terraform-provider-selectel/issues/12))
* Added more context into error messages ([#17](https://github.com/terraform-providers/terraform-provider-selectel/issues/17))
* Added tuned HTTP timeouts instead of the default ones from Go's `net/http` package ([#14](https://github.com/terraform-providers/terraform-provider-selectel/issues/14))
* Updated `go-selvpcclient` dependency to `v1.5.0` ([#14](https://github.com/terraform-providers/terraform-provider-selectel/issues/14))

## 0.3.0 (November 26, 2018)

IMPROVEMENTS:

* Updated `go-selvpcclient` dependency to `v1.4.0` ([#51](https://github.com/selectel/terraform-provider-selvpc/issues/51))
* Updated documentation for `floatingip_v2`, `license_v2` and `project_v2` resources ([#50](https://github.com/selectel/terraform-provider-selvpc/issues/50))
* Changed `TypeList` to `TypeSet` for the `servers`, `quotas`, `all_quotas`, `resource_quotas` attributes ([#48](https://github.com/selectel/terraform-provider-selvpc/issues/48))
* Added a check for error on setting non-scalars ([#52](https://github.com/selectel/terraform-provider-selvpc/issues/52))
* Added a check for if resources don’t exist during read with unsetting the ID ([#53](https://github.com/selectel/terraform-provider-selvpc/issues/53))
* Grouped attributes at the top of resources followed by the optional attributes ([#54](https://github.com/selectel/terraform-provider-selvpc/issues/54))

BUG FIXES:

* Fixed `golint` URL in the TravisCI configuration ([#49](https://github.com/selectel/terraform-provider-selvpc/issues/49))
* Fixed `all_quotas` attribute checking in the `TestAccResellV2ProjectAutoQuotas` ([#57](https://github.com/selectel/terraform-provider-selvpc/issues/57)), ([#62](https://github.com/selectel/terraform-provider-selvpc/issues/62))
* Fixed quotas in the created project of the `selvpc_resell_floatingip_v2` resource ([#58](https://github.com/selectel/terraform-provider-selvpc/issues/58))
* Fixed `structLitKeyOrder` errors in the CI ([#60](https://github.com/selectel/terraform-provider-selvpc/issues/60))

## 0.2.0 (October 3, 2018)

FEATURES:

* Added `auto_quotas` attribute for the `selvpc_resell_project_v` resource ([#41](https://github.com/selectel/terraform-provider-selvpc/issues/41))

IMPROVEMENTS:

* Added `critic` target in the `GNUmakefile` that will run `gocritic` linter. This target will be called by the Travis CI ([#43](https://github.com/selectel/terraform-provider-selvpc/issues/43))
* Updated Go version to the `1.11.1` in the Travis CI configuration ([#44](https://github.com/selectel/terraform-provider-selvpc/issues/44))

## 0.1.0 (May 13, 2018)

FEATURES:

* __New Resource:__ `selvpc_resell_project_v2` ([#3](https://github.com/selectel/terraform-provider-selvpc/issues/3))
* __New Resource:__ `selvpc_resell_floatingip_v2` ([#34](https://github.com/selectel/terraform-provider-selvpc/issues/34))
* __New Resource:__ `selvpc_resell_license_v2` ([#33](https://github.com/selectel/terraform-provider-selvpc/issues/33))
