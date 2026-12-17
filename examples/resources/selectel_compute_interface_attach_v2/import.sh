# Import the existing attachment by the cloud server UUID and the port UUID.
# Set the project of the cloud server and its pool.
export OS_DOMAIN_NAME=<domain_name>
export OS_USERNAME=<username>
export OS_PASSWORD=<password>
export INFRA_PROJECT_ID=<project_id>
export INFRA_REGION=<region>

terraform import selectel_compute_interface_attach_v2.interface_attach_1 <server_uuid>/<port_uuid>
