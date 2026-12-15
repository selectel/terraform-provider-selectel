# Create a dedicated node group
# cluster_1 has workers_type = "DEDICATED"
resource "selectel_mks_nodegroup_v2" "nodegroup_1" {
  cluster_id  = selectel_mks_cluster_v2.cluster_1.id
  project_id  = selectel_mks_cluster_v2.cluster_1.project_id
  pool        = selectel_mks_cluster_v2.cluster_1.pool
  segment     = data.selectel_dedicated_location_v1.location_1.locations[0].name
  nodes_count = 2
  cidr        = "10.2.0.0/24"

  dedicated_nodegroup_config = {
    service_uuid    = data.selectel_dedicated_configuration_v1.configuration_1.configurations[0].id
    price_plan_uuid = data.selectel_dedicated_price_plan_v1.price_plan_1.price_plans[0].id
    root_size_gb    = 100
  }

  labels = {
    "label-key0" = "label-value0"
  }
}
