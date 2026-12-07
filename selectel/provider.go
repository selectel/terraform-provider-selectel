package selectel

import (
	"context"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/mutexkv"
	"github.com/terraform-providers/terraform-provider-selectel/version"
)

const (
	objectACL                          = "acl"
	objectFloatingIP                   = "floating IP"
	objectKeypair                      = "keypair"
	objectLicense                      = "license"
	objectProject                      = "project"
	objectProjectQuotas                = "quotas for project"
	objectRole                         = "role"
	objectSubnet                       = "subnet"
	objectToken                        = "token"
	objectTopic                        = "topic"
	objectUser                         = "user"
	objectServiceUser                  = "service user"
	objectS3Credentials                = "s3 credentials"
	objectSAMLFederation               = "saml federation"
	objectSAMLFederationCertificate    = "saml federation certificate"
	objectSAMLFederationGroupMappings  = "saml federation group mappings"
	objectOIDCFederation               = "oidc federation"
	objectOIDCFederationGroupMappings  = "oidc federation group mappings"
	objectGroup                        = "group"
	objectGroupMembership              = "group-membership"
	objectCluster                      = "cluster"
	objectKubeConfig                   = "kubeconfig"
	objectKubeVersions                 = "kube-versions"
	objectNodegroup                    = "nodegroup"
	objectDomain                       = "domain"
	objectRecord                       = "record"
	objectZone                         = "zone"
	objectRRSet                        = "rrset"
	objectDatastore                    = "datastore"
	objectDatabase                     = "database"
	objectGrant                        = "grant"
	objectExtension                    = "extension"
	objectDatastoreTypes               = "datastore-types"
	objectAvailableExtensions          = "available-extensions"
	objectFlavors                      = "flavors"
	objectConfigurationParameters      = "configuration-parameters"
	objectShardGroup                   = "shard-group"
	objectUserSettingParameters        = "user-setting-parameters"
	objectRoles                        = "roles"
	objectPrometheusMetricToken        = "prometheus-metric-token"
	objectFeatureGates                 = "feature-gates"
	objectAdmissionControllers         = "admission-controllers"
	objectLogicalReplicationSlot       = "logical-replication-slot"
	objectRegistry                     = "registry"
	objectRegistryToken                = "registry token"
	objectSecret                       = "secret"
	objectCertificate                  = "certificate"
	objectDedicatedServer              = "dedicated-server"
	objectOS                           = "os"
	objectLocation                     = "location"
	objectPricePlan                    = "price-plan"
	objectNetwork                      = "dedicated-network"
	objectCloudBackupPlan              = "cloud-backup-plan"
	objectCloudBackupCheckpoint        = "cloud-backup-checkpoint"
	objectGlobalRouterZone             = "global-router-zone"
	objectGlobalRouterService          = "global-router-service"
	objectGlobalRouterQuota            = "global-router-quota"
	objectGlobalRouterZoneGroup        = "global-router-zone-group"
	objectGlobalRouterRouter           = "global-router-router"
	objectGlobalRouterVPCNetwork       = "global-router-vpc-network"
	objectGlobalRouterDedicatedNetwork = "global-router-dedicated-network"
	objectGlobalRouterVPCSubnet        = "global-router-vpc-subnet"
	objectGlobalRouterDedicatedSubnet  = "global-router-dedicated-subnet"
	objectGlobalRouterStaticRoute      = "global-router-static-route"
	objectPrivateDNSService            = "private-dns-service"
	objectPrivateDNSZone               = "private-dns-zone"
	objectPublicPort                   = "public-port"
)

// This is a global MutexKV for use within this plugin.
var selMutexKV = mutexkv.NewMutexKV()

// Provider returns the Selectel terraform provider.
func Provider(providerVersion string) *schema.Provider {
	p := &schema.Provider{
		Schema: map[string]*schema.Schema{
			"project_id": {
				Type:        schema.TypeString,
				Optional:    true,
				DefaultFunc: schema.EnvDefaultFunc("INFRA_PROJECT_ID", nil),
				Description: "VPC project ID to import resources that need the project scope auth token.",
			},
			"region": {
				Type:        schema.TypeString,
				Optional:    true,
				DefaultFunc: schema.EnvDefaultFunc("INFRA_REGION", nil),
				Description: "VPC region to import resources associated with the specific region.",
			},
			"auth_url": {
				Type:        schema.TypeString,
				Required:    true,
				DefaultFunc: schema.EnvDefaultFunc("OS_AUTH_URL", nil),
				Description: "Base url to work with auth API (Keystone URL).",
			},
			"auth_region": {
				Type:        schema.TypeString,
				Required:    true,
				DefaultFunc: schema.EnvDefaultFunc("OS_REGION_NAME", nil),
				Description: "Region for Keystone and Resell API URLs.",
			},
			"domain_name": {
				Type:        schema.TypeString,
				Required:    true,
				DefaultFunc: schema.EnvDefaultFunc("OS_DOMAIN_NAME", nil),
				Description: "Your domain name i.e. your account id",
			},
			"username": {
				Type:        schema.TypeString,
				Required:    true,
				DefaultFunc: schema.EnvDefaultFunc("OS_USERNAME", nil),
				Description: "Service user username",
			},
			"user_domain_name": {
				Type:        schema.TypeString,
				Optional:    true,
				DefaultFunc: schema.EnvDefaultFunc("OS_USER_DOMAIN_NAME", nil),
				Description: "Used for service accounts in other domain. If you don't know exactly what this field means then don't use it",
			},
			"password": {
				Type:        schema.TypeString,
				Required:    true,
				Sensitive:   true,
				DefaultFunc: schema.EnvDefaultFunc("OS_PASSWORD", nil),
				Description: "Service user password",
			},
		},
		DataSourcesMap: map[string]*schema.Resource{
			"selectel_domains_domain_v1":                           dataSourceDomainsDomainV1(),
			"selectel_domains_zone_v2":                             dataSourceDomainsZoneV2(),
			"selectel_domains_rrset_v2":                            dataSourceDomainsRRSetV2(),
			"selectel_dbaas_datastore_type_v1":                     dataSourceDBaaSDatastoreTypeV1(),
			"selectel_dbaas_datastore_type_v2":                     dataSourceDBaaSV2DatastoreType(),
			"selectel_dbaas_available_extension_v1":                dataSourceDBaaSAvailableExtensionV1(),
			"selectel_dbaas_flavor_v1":                             dataSourceDBaaSFlavorV1(),
			"selectel_dbaas_flavor_v2":                             dataSourceDBaaSV2Flavor(),
			"selectel_dbaas_configuration_parameter_v1":            dataSourceDBaaSConfigurationParameterV1(),
			"selectel_dbaas_roles_v1":                              dataSourceDBaaSRolesV1(),
			"selectel_dbaas_user_setting_parameter_v1":             dataSourceDBaaSUserSettingParameterV1(),
			"selectel_dbaas_clickhouse_configuration_parameter_v2": dataSourceDBaaSV2ClickhouseConfigurationParameter(),
			"selectel_dbaas_prometheus_metric_token_v1":            dataSourceDBaaSPrometheusMetricTokenV1(),
			"selectel_mks_kubeconfig_v1":                           dataSourceMKSKubeconfigV1(),
			"selectel_mks_kube_versions_v1":                        dataSourceMKSKubeVersionsV1(),
			"selectel_mks_feature_gates_v1":                        dataSourceMKSFeatureGatesV1(),
			"selectel_mks_admission_controllers_v1":                dataSourceMKSAdmissionControllersV1(),
			"selectel_dedicated_servers_v1":                        dataSourceDedicatedServersV1(),
			"selectel_dedicated_configuration_v1":                  dataSourceDedicatedConfigurationV1(),
			"selectel_dedicated_os_v1":                             dataSourceDedicatedOSV1(),
			"selectel_dedicated_location_v1":                       dataSourceDedicatedLocationV1(),
			"selectel_dedicated_price_plan_v1":                     dataSourceDedicatedPricePlanV1(),
			"selectel_dedicated_public_subnet_v1":                  dataSourceDedicatedPublicSubnetV1(),
			"selectel_dedicated_private_subnet_v1":                 dataSourceDedicatedPrivateSubnetV1(),
			"selectel_cloudbackup_plan_v2":                         dataSourceCloudBackupPlanV2(),
			"selectel_cloudbackup_checkpoint_v2":                   dataSourceCloudBackupCheckpointV2(),
			"selectel_global_router_service_v1":                    dataSourceGlobalRouterServiceV1(),
			"selectel_global_router_zone_v1":                       dataSourceGlobalRouterZoneV1(),
			"selectel_global_router_quota_v1":                      dataSourceGlobalRouterQuotaV1(),
			"selectel_global_router_zone_group_v1":                 dataSourceGlobalRouterZoneGroupV1(),
			"selectel_vpc_network_v2":                              dataSourceVPCNetworkV2(),
			"selectel_vpc_network_subnet_v2":                       dataSourceVPCNetworkSubnetV2(),
			"selectel_vpc_port_v2":                                 dataSourceVPCPortV2(),
			"selectel_vpc_router_v2":                               dataSourceVPCRouterV2(),
			"selectel_vpc_secgroup_v2":                             dataSourceVPCSecGroupV2(),
		},
		ResourcesMap: map[string]*schema.Resource{
			"selectel_vpc_floatingip_v2":                            resourceVPCFloatingIPV2(),
			"selectel_vpc_keypair_v2":                               resourceVPCKeypairV2(),
			"selectel_dedicated_ssh_keys_v1":                        resourceDedicatedSSHKeysV1(),
			"selectel_vpc_license_v2":                               resourceVPCLicenseV2(),
			"selectel_vpc_project_v2":                               resourceVPCProjectV2(),
			"selectel_vpc_subnet_v2":                                resourceDeprecatedVPCSubnetV2(),
			"selectel_vpc_public_subnet_v2":                         resourceVPCPublicSubnetV2(),
			"selectel_iam_serviceuser_v1":                           resourceIAMServiceUserV1(),
			"selectel_iam_user_v1":                                  resourceIAMUserV1(),
			"selectel_iam_s3_credentials_v1":                        resourceIAMS3CredentialsV1(),
			"selectel_iam_saml_federation_v1":                       resourceIAMSAMLFederationV1(),
			"selectel_iam_saml_federation_certificate_v1":           resourceIAMSAMLFederationCertificateV1(),
			"selectel_iam_saml_federation_group_mappings_v1":        resourceIAMSAMLFederationGroupMappingsV1(),
			"selectel_iam_oidc_federation_v1":                       resourceIAMOIDCFederationV1(),
			"selectel_iam_oidc_federation_group_mappings_v1":        resourceIAMOIDCFederationGroupMappingsV1(),
			"selectel_iam_group_v1":                                 resourceIAMGroupV1(),
			"selectel_iam_group_membership_v1":                      resourceIAMGroupMembershipV1(),
			"selectel_mks_cluster_v1":                               resourceMKSClusterV1(),
			"selectel_mks_nodegroup_v1":                             resourceMKSNodegroupV1(),
			"selectel_domains_domain_v1":                            resourceDomainsDomainV1(),
			"selectel_domains_record_v1":                            resourceDomainsRecordV1(),
			"selectel_domains_zone_v2":                              resourceDomainsZoneV2(),
			"selectel_domains_rrset_v2":                             resourceDomainsRRSetV2(),
			"selectel_dbaas_datastore_v1":                           resourceDBaaSDatastoreV1(), // DEPRECATED
			"selectel_dbaas_postgresql_datastore_v1":                resourceDBaaSPostgreSQLDatastoreV1(),
			"selectel_dbaas_mysql_datastore_v1":                     resourceDBaaSMySQLDatastoreV1(),
			"selectel_dbaas_redis_datastore_v1":                     resourceDBaaSRedisDatastoreV1(),
			"selectel_dbaas_user_v1":                                resourceDBaaSUserV1(),
			"selectel_dbaas_database_v1":                            resourceDBaaSDatabaseV1(), // DEPRECATED
			"selectel_dbaas_postgresql_database_v1":                 resourceDBaaSPostgreSQLDatabaseV1(),
			"selectel_dbaas_mysql_database_v1":                      resourceDBaaSMySQLDatabaseV1(),
			"selectel_dbaas_grant_v1":                               resourceDBaaSGrantV1(),
			"selectel_dbaas_extension_v1":                           resourceDBaaSExtensionV1(), // DEPRECATED
			"selectel_dbaas_postgresql_extension_v1":                resourceDBaaSPostgreSQLExtensionV1(),
			"selectel_dbaas_prometheus_metric_token_v1":             resourceDBaaSPrometheusMetricTokenV1(),
			"selectel_dbaas_postgresql_logical_replication_slot_v1": resourceDBaaSPostgreSQLLogicalReplicationSlotV1(),
			"selectel_dbaas_kafka_acl_v1":                           resourceDBaaSKafkaACLV1(),
			"selectel_dbaas_kafka_datastore_v1":                     resourceDBaaSKafkaDatastoreV1(),
			"selectel_dbaas_kafka_topic_v1":                         resourceDBaaSKafkaTopicV1(),
			"selectel_dbaas_firewall_v1":                            resourceDBaaSFirewallV1(),
			"selectel_dbaas_clickhouse_datastore_v2":                resourceDBaaSV2ClickhouseDatastore(),
			"selectel_dbaas_clickhouse_shard_group_v2":              resourceDBaaSV2ClickhouseShardGroup(),
			"selectel_dbaas_opensearch_datastore_v2":                resourceDBaaSV2OpensearchDatastore(),
			"selectel_craas_registry_v1":                            resourceCRaaSRegistryV1(),
			"selectel_craas_token_v1":                               resourceCRaaSTokenV1(),
			"selectel_craas_token_v2":                               resourceCRaaSTokenV2(),
			"selectel_secretsmanager_secret_v1":                     resourceSecretsManagerSecretV1(),
			"selectel_secretsmanager_certificate_v1":                resourceSecretsManagerCertificateV1(),
			"selectel_dedicated_server_v1":                          resourceDedicatedServerV1(),
			"selectel_cloudbackup_plan_v2":                          resourceCloudBackupPlanV2(),
			"selectel_global_router_router_v1":                      resourceGlobalRouterRouterV1(),
			"selectel_global_router_vpc_network_v1":                 resourceGlobalRouterVPCNetworkV1(),
			"selectel_global_router_dedicated_network_v1":           resourceGlobalRouterDedicatedNetworkV1(),
			"selectel_global_router_vpc_subnet_v1":                  resourceGlobalRouterVPCSubnetV1(),
			"selectel_global_router_dedicated_subnet_v1":            resourceGlobalRouterDedicatedSubnetV1(),
			"selectel_global_router_static_route_v1":                resourceGlobalRouterStaticRouteV1(),
			"selectel_private_dns_service_v1":                       resourcePrivateDNSServiceV1(),
			"selectel_private_dns_zone_v1":                          resourcePrivateDNSZoneV1(),
			"selectel_dedicated_private_subnet_v1":                  resourceDedicatedPrivateSubnetV1(),
			"selectel_vpc_public_port_v1":                           resourceVPCPublicPortV1(),
			"selectel_vpc_network_v2":                               resourceVPCNetworkV2(),
			"selectel_vpc_network_subnet_v2":                        resourceVPCNetworkSubnetV2(),
			"selectel_vpc_network_subnet_route_v2":                  resourceVPCNetworkSubnetRouteV2(),
			"selectel_vpc_port_v2":                                  resourceVPCPortV2(),
			"selectel_vpc_port_forwarding_v2":                       resourceVPCPortForwardingV2(),
			"selectel_vpc_floatingip_associate_v2":                  resourceVPCFloatingIPAssociateV2(),
			"selectel_vpc_router_v2":                                resourceVPCRouterV2(),
			"selectel_vpc_router_interface_v2":                      resourceVPCRouterInterfaceV2(),
			"selectel_vpc_router_route_v2":                          resourceVPCRouterRouteV2(),
			"selectel_vpc_router_routes_v2":                         resourceVPCRouterRoutesV2(),
			"selectel_vpc_rbac_policy_v2":                           resourceVPCRBACPolicyV2(),
			"selectel_vpc_secgroup_v2":                              resourceVPCSecGroupV2(),
			"selectel_vpc_secgroup_rule_v2":                         resourceVPCSecGroupRuleV2(),
			"selectel_vpc_port_secgroup_associate_v2":               resourceVPCPortSecGroupAssociateV2(),
		},
	}

	p.ConfigureContextFunc = func(_ context.Context, d *schema.ResourceData) (any, diag.Diagnostics) {
		userAgent := p.UserAgent(version.ProviderName, providerVersion)
		client, diagErr := configureProvider(d, userAgent)
		if diagErr != nil {
			return nil, diagErr
		}

		return client, nil
	}

	return p
}

func configureProvider(d *schema.ResourceData, userAgent string) (any, diag.Diagnostics) {
	config, diagError := getConfig(d, userAgent)
	if diagError != nil {
		return nil, diagError
	}

	return config, nil
}
