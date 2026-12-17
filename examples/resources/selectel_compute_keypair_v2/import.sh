# Import the existing SSH key of the service user by its name.
# Set the project and the pool of the SSH key.
export OS_DOMAIN_NAME=<domain_name>
export OS_USERNAME=<username>
export OS_PASSWORD=<password>
export INFRA_PROJECT_ID=<project_id>
export INFRA_REGION=<region>

terraform import selectel_compute_keypair_v2.keypair_1 <keypair_name>
