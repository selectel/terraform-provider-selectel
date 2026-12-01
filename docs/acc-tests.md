# Acceptance tests

## Running Acceptance tests

All acceptance tests require the following environment variables to be set:

```sh
export OS_AUTH_URL="example.com"
export OS_REGION_NAME="region-1"
export OS_DOMAIN_NAME="123456"          # your account ID
export OS_USERNAME="your-service-user"
export OS_PASSWORD="your-service-password"
```

For tests that require a project scope, also set the project and its region. The block storage tests use the `ru-6b` zone, so set `ru-6`:

```sh
export INFRA_PROJECT_ID="your-project-id"
export INFRA_REGION="ru-6"
```

The block storage, image and cloud server tests (`TestAccSelectelComputeInstanceV2_*` and the tests of the other `selectel_compute_*_v2` resources and data sources) run with `ru-6`. The cloud server tests are skipped in any other pool, except the preemptible cloud server test (`TestAccSelectelComputeInstanceV2_Preemptible`): it runs only with `ru-9`, because `ru-6` does not place preemptible cloud servers. Run it separately:

```sh
export INFRA_PROJECT_ID="your-project-id"
export INFRA_REGION="ru-9"
```

For the public subnet test (`TestAccVPCV2SubnetBasic`), you can optionally set the prefix length of the created subnet (an integer from 24 to 29, `29` by default), for example, if you are limited by address pool quotas:

```sh
export SELECTEL_ACC_PUBLIC_SUBNET_PREFIX_LENGTH="28"
```

Run all tests:
```sh
make testacc
```

Run specific tests (`TESTARGS` is passed to `go test`, `-run` takes a regex):
```sh
make testacc TEST=./selectel TESTARGS='-run=^TestAccVPCV2Project -v'
```

## Running Acceptance tests for Global Router

Acceptance tests for Global Router requires definition Environment variables, because tests use references on existing Network resources in Cloud and Dedicated servers.

The full list of required environment values is:
```sh
export GLOBAL_ROUTER_DEDICATED_REGION=SPB-1
export GLOBAL_ROUTER_DEICATED_NETWORK_VLAN=123

export GLOBAL_ROUTER_SUBNET_CIDR=10.1.11.0/24
export GLOBAL_ROUTER_SUBNET_GATEWAY=10.1.11.2
export GLOBAL_ROUTER_SUBNET_SERVICE_ADDR1=10.1.11.253
export GLOBAL_ROUTER_SUBNET_SERVICE_ADDR2=10.1.11.254

export GLOBAL_ROUTER_CLOUD_REGION=ru-1
export GLOBAL_ROUTER_CLOUD_PROJECT_ID=222222222222222222222222222222222

export GLOBAL_ROUTER_STATIC_ROUTE_CIDR=0.0.0.0/0
export GLOBAL_ROUTER_STATIC_ROUTE_NEXT_HOP=10.1.11.3
```