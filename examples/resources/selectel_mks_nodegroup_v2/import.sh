# Set the project and pool containing the node group.
export OS_DOMAIN_NAME=<domain_name>
export OS_USERNAME=<username>
export OS_PASSWORD=<password>
export INFRA_PROJECT_ID=<project_id>
export INFRA_REGION=<pool>

terraform import selectel_mks_nodegroup_v2.nodegroup_1 <cluster_id>/<nodegroup_id>
