---
page_title: "Selectel: selectel_dedicated_price_plan_v1"
description: |-
  Provides a list of available price plans for dedicated servers. For more information about payment models for dedicated servers, see the [official Selectel documentation](https://docs.selectel.ru/en/dedicated/about/payment/).
---

# selectel\_dedicated\_price\_plan\_v1

Provides a list of available price plans for dedicated servers. For more information about payment models for dedicated servers, see the [official Selectel documentation](https://docs.selectel.ru/en/dedicated/about/payment/).

## Example Usage

```terraform
data "selectel_dedicated_price_plan_v1" "server_price_plan" {
  filter {
    name = "1 day"
  }
}
```

## Argument Reference

* `filter` - (Optional) Values to filter available price plans.

  * `name` - (Optional) Name of the price plan to search, for example, `1 day`. Learn more about [Payment models](https://docs.selectel.ru/en/dedicated/about/payment/).

## Attributes Reference

* `price_plans` - List of the available price plans:

  * `id` - Unique identifier of the price plan.

  * `name` - Price plan name. The [selectel_dedicated_server_v1](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/dedicated_server_v1) resource takes this value in `price_plan_name`.
