---
page_title: "Selectel: selectel_private_dns_service_v1"
description: |-
  Creates and manages a DNS service in Selectel Private DNS using public API v1
---

# selectel\_private\_dns\_service\_v1

Creates and manages a private DNS service for connecting a network to private DNS using public API v1. For more information about private DNS, see the [official Selectel documentation](https://docs.selectel.ru/en/cloud-servers/private-dns/).

## Example usage

```terraform
resource "selectel_private_dns_service_v1" "service_1" {
	region     = "ru-1"
	project_id = selectel_vpc_project_v2.project_1.id
	network_id = openstack_networking_network_v2.network_1.id
	is_recursor_enabled = true

	depends_on = [
		openstack_networking_network_v2.network_1
    ]
}
```

## Argument Reference

* `project_id` - (Required) Unique identifier of the associated project. Retrieved from the [selectel_vpc_project_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/vpc_project_v2) resource. Learn more about [Projects](https://docs.selectel.ru/en/control-panel-actions/projects/about-projects/).

* `region` - (Required) Pool where the network is located, for example, `ru-3`. Learn more about available pools in the [Availability matrix](https://docs.selectel.ru/en/control-panel-actions/availability-matrix/).

* `network_id` - (Required) Unique identifier of a network to connect to the DNS service. Retrieved from the [openstack_networking_network_v2](https://registry.terraform.io/providers/terraform-provider-openstack/openstack/latest/docs/resources/networking_network_v2) resource. Learn more about [Networks](https://docs.selectel.ru/en/cloud-networks/private-networks-and-subnets/).

* `is_recursor_enabled` - (Optional) Enables or disables a recursive resolver that allows the service to resolve public domain names. Boolean flag, the default value is `false`.

## Attributes Reference

* `high_availability` - Shows whether the DNS service runs in high availability mode with two instances instead of one.

* `addresses` - List of the DNS service IP addresses:
  * `address` - IP addresses in a subnet for accessing the DNS service.
  * `cidr` - Subnet IP address range in CIDR notation.

## Import

You can import a DNS service:

```shell
export OS_DOMAIN_NAME=<account_id>
export OS_USERNAME=<username>
export OS_PASSWORD=<password>
export OS_AUTH_URL=<auth_url>
export OS_REGION_NAME=<auth_region>
export INFRA_PROJECT_ID=<selectel_project_id>
export INFRA_REGION=<selectel_pool>
terraform import selectel_private_dns_service_v1.service_1 <service_id>
```

where:

* `<account_id>` — Selectel account ID. The account ID is in the top right corner of the [Control panel](https://my.selectel.ru/). Learn more about [Registration](https://docs.selectel.ru/en/account/registration/).

* `<username>` — Name of the service user. To get the name, in the [Control panel](https://my.selectel.ru/iam/service-users), go to **IAM** ⟶ **Service users** ⟶ copy the name of the required user. Learn more about [Service users](https://docs.selectel.ru/en/access-control/users/about/user-types/).

* `<password>` — Password of the service user.

* `<auth_url>` — Authentication endpoint used by the provider. Obtain it from the [list of URLs](https://docs.selectel.ru/en/api/urls/).

* `<auth_region>` — Authentication region matching the selected authentication endpoint. Use the value from your configured provider.

* `<selectel_project_id>` — Unique identifier of the associated project. To get the ID, in the [Control panel](https://my.selectel.ru/iam/projects), go to **IAM** ⟶ **Projects** ⟶ copy the ID of the required project. The service user must have access to this project. You can set the provider's `project_id` argument instead of `INFRA_PROJECT_ID`. Learn more about [Projects](https://docs.selectel.ru/en/access-control/projects/about-projects/).

* `<selectel_pool>` — Pool where the network connected to the DNS service is located, for example, `ru-3`. To get information about the pool, in the [Control panel](https://my.selectel.ru/vpc/), go to **Products** ⟶ **Cloud Servers** ⟶ **Private DNS** ⟶ the **DNS Resolvers** tab. The pool is under the network name. You can set the provider's `region` argument instead of `INFRA_REGION`.

* `<service_id>` — Unique identifier of the DNS service, for example, `b311ce58-2658-46b5-b733-7a0f418703f2`. To get the service ID, use the List services method of the [Private DNS API](https://docs.selectel.ru/en/api/private-dns/). The required service has the ID of the connected network in the `network_id` field.
