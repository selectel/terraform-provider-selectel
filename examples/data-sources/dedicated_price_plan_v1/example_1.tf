data "selectel_dedicated_price_plan_v1" "server_price_plan" {
  filter {
    name = "1 day"
  }
}
