---
page_title: "Selectel: selectel_private_dns_zone_v1"
description: |-
  Creates and manages a DNS zone and record sets in Selectel Private DNS using public API v1
---

# selectel\_private\_dns\_zone\_v1

Creates and manages a private DNS zone and its record sets using public API v1. For more information about private DNS, see the [official Selectel documentation](https://docs.selectel.ru/en/cloud-servers/private-dns/).

Within a single pool in a project, you can create no more than 100 zones. The maximum number of resource records in a zone is 1,000. For more information about Selectel infrastructure, see the [official Selectel documentation](https://docs.selectel.ru/en/infrastructure/locations/#pool). For more information about projects, see the [official Selectel documentation](https://docs.selectel.ru/en/access-control/projects/about-projects/).

## Example usage

```terraform
resource "selectel_private_dns_zone_v1" "zone_1" {
	region     = "ru-1"
	project_id = selectel_vpc_project_v2.project_1.id
	domain     = "example.com."
	records {
		domain = "sub.example.com."
		type   = "A"
		values = [
			"192.168.0.2",
		]
	}
}
```

## Argument Reference

* `project_id` - (Required) Unique identifier of the associated project. Retrieved from the [selectel_vpc_project_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/vpc_project_v2) resource. Learn more about [Projects](https://docs.selectel.ru/en/control-panel-actions/projects/about-projects/).

* `region` - (Required) Pool where the DNS zone is located, for example, `ru-3`. Learn more about available pools in the [Availability matrix](https://docs.selectel.ru/en/control-panel-actions/availability-matrix/#private-dns).

* `domain` - (Required) Zone domain name, must be a fully qualified domain name (FQDN).

* `ttl` - (Optional) Time to live (TTL) in seconds for the zone, the default value is 3 600.

* `records` - (Optional) List of the zone record sets. Records that Selectel creates automatically when the zone is connected to a network, for example, records for network ports, are not included in the list and are not managed by the resource:
  * `domain` - (Required) Domain of the record set, must be an FQDN.
  * `type` - (Required) Record set type. Available types are `A`, `AAAA`, `MX`, `TXT`, `CNAME`.
  * `ttl` - (Optional) Time to live (TTL) in seconds for the record. If not specified, zone TTL is used for the record.
  * `values` - (Required) List of record set values.

## Attributes Reference

* `serial_number` - Zone SOA serial number.

* `bindings` - List of the networks that the zone is connected to:
  * `resource_id` - Unique identifier of the network.
  * `resource_type` - Type of the connected resource. The value is `network`.

## Import

You can import a zone:

```shell
export OS_DOMAIN_NAME=<account_id>
export OS_USERNAME=<username>
export OS_PASSWORD=<password>
export OS_AUTH_URL=<auth_url>
export OS_REGION_NAME=<auth_region>
export INFRA_PROJECT_ID=<selectel_project_id>
export INFRA_REGION=<selectel_pool>
terraform import selectel_private_dns_zone_v1.zone_1 <zone_id>
```

where:

* `<account_id>` — Selectel account ID. The account ID is in the top right corner of the [Control panel](https://my.selectel.ru/). Learn more about [Registration](https://docs.selectel.ru/en/account/registration/).

* `<username>` — Name of the service user. To get the name, in the [Control panel](https://my.selectel.ru/iam/service-users), go to **IAM** ⟶ **Service users** ⟶ copy the name of the required user. Learn more about [Service users](https://docs.selectel.ru/en/access-control/users/about/user-types/).

* `<password>` — Password of the service user.

* `<auth_url>` — Authentication endpoint used by the provider. Obtain it from the [list of URLs](https://docs.selectel.ru/en/api/urls/).

* `<auth_region>` — Authentication region matching the selected authentication endpoint. Use the value from your configured provider.

* `<selectel_project_id>` — Unique identifier of the associated project. To get the ID, in the [Control panel](https://my.selectel.ru/iam/projects), go to **IAM** ⟶ **Projects** ⟶ copy the ID of the required project. The service user must have access to this project. You can set the provider's `project_id` argument instead of `INFRA_PROJECT_ID`. Learn more about [Projects](https://docs.selectel.ru/en/access-control/projects/about-projects/).

* `<selectel_pool>` — Pool where the zone is located, for example, `ru-3`. To get information about the pool, in the [Control panel](https://my.selectel.ru/vpc/), go to **Products** ⟶ **Cloud Servers** ⟶ **Private DNS** ⟶ the **DNS zones** tab. The pool is in the card of the required zone. You can set the provider's `region` argument instead of `INFRA_REGION`.

* `<zone_id>` — Unique identifier of the zone, for example, `b311ce58-2658-46b5-b733-7a0f418703f2`. To get the zone ID, in the [Control panel](https://my.selectel.ru/vpc/), go to **Products** ⟶ **Cloud Servers** ⟶ **Private DNS** ⟶ the **DNS zones** tab ⟶ copy the ID in the card of the required zone.
