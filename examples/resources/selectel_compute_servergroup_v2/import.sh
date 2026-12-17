# Import the existing placement group by its UUID.
# Set the project of the placement group and its pool.
export OS_DOMAIN_NAME=<domain_name>
export OS_USERNAME=<username>
export OS_PASSWORD=<password>
export INFRA_PROJECT_ID=<project_id>
export INFRA_REGION=<region>

terraform import selectel_compute_servergroup_v2.servergroup_1 <servergroup_uuid>
