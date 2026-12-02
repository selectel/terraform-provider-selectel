---
page_title: "Selectel: selectel_dbaas_flavor_v1"
description: |-
  Provides a list of flavors available in Selectel Managed Databases.
---

# selectel\_dbaas\_flavors_v1

Provides a list of flavors available in Managed Databases. Applicable to PostgreSQL, PostgreSQL for 1C, PostgreSQL TimescaleDB, PostgreSQL PGVector, MySQL semi-sync, MySQL sync, Redis, and Kafka clusters. To get flavors for ClickHouse or OpenSearch clusters, use the [selectel_dbaas_flavor_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/data-sources/dbaas_flavor_v2) data source. For more information about available configurations, see the official Selectel documentation for [PostgreSQL](https://docs.selectel.ru/en/cloud/managed-databases/postgresql/configurations/), [PostgreSQL for 1C](https://docs.selectel.ru/en/cloud/managed-databases/postgresql-for-1c/configurations-1c/), [PostgreSQL TimescaleDB](https://docs.selectel.ru/en/cloud/managed-databases/timescaledb/configurations/), [PostgreSQL PGVector](https://docs.selectel.ru/en/managed-databases/pgvector/configurations/), [MySQL semi-sync](https://docs.selectel.ru/en/cloud/managed-databases/mysql-semi-sync/configurations/), [MySQL sync](https://docs.selectel.ru/en/cloud/managed-databases/mysql-sync/configurations/), [Redis](https://docs.selectel.ru/en/cloud/managed-databases/redis/configurations/), and [Kafka](https://docs.selectel.ru/en/cloud/managed-databases/kafka/configurations/).

## Example Usage

```terraform
data "selectel_dbaas_flavor_v1" "flavor" {
  project_id = selectel_vpc_project_v2.project_1.id
  region     = "ru-3"
}
```

## Argument Reference

* `project_id` - (Required) Unique identifier of the associated project. Retrieved from the [selectel_vpc_project_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/vpc_project_v2) resource. Learn more about [Projects](https://docs.selectel.ru/en/control-panel-actions/projects/about-projects/).

* `region` - (Required) Pool where the database is located, for example, `ru-3`. Learn more about available pools in the [Availability matrix](https://docs.selectel.ru/en/control-panel-actions/availability-matrix/#managed-databases).

* `filter` - (Optional) Values to filter available flavors:

  * `vcpus` - (Optional) Number of vCPUs.

  * `ram` - (Optional) Amount of RAM in MB.

  * `disk` - (Optional) Volume size in GB.

  * `fl_size` - (Optional) Line of flavors. Available values are `standard` (for the Standard, CPU, and Memory lines) and `high_freq` (for the HighFreq line). Learn more about available lines for [PostgreSQL](https://docs.selectel.ru/en/cloud/managed-databases/postgresql/configurations/), [PostgreSQL for 1C](https://docs.selectel.ru/en/cloud/managed-databases/postgresql-for-1c/configurations-1c/), [PostgreSQL TimescaleDB](https://docs.selectel.ru/en/cloud/managed-databases/timescaledb/configurations/), [PostgreSQL PGVector](https://docs.selectel.ru/en/managed-databases/pgvector/configurations/), [MySQL semi-sync](https://docs.selectel.ru/en/cloud/managed-databases/mysql-semi-sync/configurations/), [MySQL sync](https://docs.selectel.ru/en/cloud/managed-databases/mysql-sync/configurations/), [Redis](https://docs.selectel.ru/en/cloud/managed-databases/redis/configurations/), and [Kafka](https://docs.selectel.ru/en/cloud/managed-databases/kafka/configurations/).

  * `datastore_type_id` - (Optional) Unique identifier of the cluster type.

## Attributes Reference

* `flavors` - List of available flavors.

  * `id` - Unique identifier of the flavor.

  * `name` - Flavor name.

  * `description` - Flavor description.

  * `vcpus` - Number of vCPUs.

  * `ram` - Amount of RAM in MB.

  * `disk` - Volume size in GB.

  * `fl_size` - Line of flavors.

  * `datastore_type_ids` - List of cluster types that support this flavor.
