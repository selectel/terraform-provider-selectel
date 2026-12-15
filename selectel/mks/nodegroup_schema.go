package mks

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	mksclient "github.com/selectel/mks-go/v2/pkg/mksclient"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

var nodegroupDocs = schemadoc.Resource{Name: "node group", Location: "managed-kubernetes"}

var configurationsLink = schemadoc.Link{
	Title: "Configurations",
	URL:   "https://docs.selectel.ru/en/managed-kubernetes/node-groups/configurations/",
}

var (
	nodegroupTaintAttrTypes = map[string]attr.Type{
		"key":    types.StringType,
		"value":  types.StringType,
		"effect": types.StringType,
	}
	nodegroupNodeAttrTypes = map[string]attr.Type{
		"id":       types.StringType,
		"ip":       types.StringType,
		"hostname": types.StringType,
	}
	nodegroupCloudConfigAttrTypes = map[string]attr.Type{
		"flavor_id":    types.StringType,
		"cpus":         types.Int64Type,
		"ram_mb":       types.Int64Type,
		"volume_gb":    types.Int64Type,
		"volume_type":  types.StringType,
		"local_volume": types.BoolType,
	}
	nodegroupDedicatedConfigAttrTypes = map[string]attr.Type{
		"service_uuid":             types.StringType,
		"price_plan_uuid":          types.StringType,
		"root_size_gb":             types.Int64Type,
		"create_storage_partition": types.BoolType,
		"currency":                 types.StringType,
	}
)

func (r *nodegroupResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	computedString := func() schema.StringAttribute {
		return schema.StringAttribute{
			Computed:      true,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}
	replacedString := func() schema.StringAttribute {
		return schema.StringAttribute{
			Optional:      true,
			Computed:      true,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), schemadoc.RequiresReplace()},
		}
	}
	replacedBool := func() schema.BoolAttribute {
		return schema.BoolAttribute{
			Optional:      true,
			Computed:      true,
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown(), schemadoc.BoolRequiresReplace()},
		}
	}
	autoscaleLimit := schema.Int64Attribute{Optional: true}
	flavorOrCPUs := schemadoc.ExactlyOneOf("cloud_nodegroup_config.flavor_id", "cloud_nodegroup_config.cpus")
	blockChoice := schemadoc.ExactlyOneOf("cloud_nodegroup_config", "dedicated_nodegroup_config")

	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates and manages a Managed Kubernetes node group using public API v2. " +
			"For more information about node groups, see the [official Selectel documentation](https://docs.selectel.ru/en/managed-kubernetes/node-groups/).\n\n" +
			"A cluster with `workers_type = \"CLOUD\"` takes only cloud node groups, and a cluster with `workers_type = \"DEDICATED\"` takes only dedicated node groups.\n\n" +
			"The API does not return `cpus` and `ram_mb`, so after an import of a node group created with them " +
			"the plan replaces the node group unless they are in `lifecycle.ignore_changes`. " +
			"The API does not return `currency` either, so after an import the plan replaces a dedicated node group configured with it " +
			"unless it is in `lifecycle.ignore_changes`.\n\n" +
			"Dedicated node groups of one cluster that one Terraform run creates are created one at a time. " +
			"Each of them waits until the other node groups of the cluster are `ACTIVE`, and the wait counts toward the create timeout. " +
			"A node group in the `ERROR` status stops the create. " +
			"The default create and update timeouts of a dedicated node group are 160 minutes.\n\n" +
			"A cluster created inside its maintenance window can enter the `MAINTENANCE` status at once. " +
			"A node group created in the same apply then fails with a conflict error, and a later apply creates it. " +
			"Learn more about [" + maintenanceWindowLink.Title + "](" + maintenanceWindowLink.URL + ").",
		Attributes: map[string]schema.Attribute{
			"id": nodegroupDocs.String(computedString(), schemadoc.Field{
				Definition: "Unique identifier of the node group in the `<cluster_id>/<nodegroup_id>` format.",
			}),
			"cluster_id": nodegroupDocs.String(schema.StringAttribute{
				Required:      true,
				Validators:    []validator.String{schemadoc.UUID()},
				PlanModifiers: []planmodifier.String{schemadoc.RequiresReplace()},
			}, schemadoc.Field{
				Definition: "Unique identifier of the associated Managed Kubernetes cluster.",
				Source:     schemadoc.FromResource("selectel_mks_cluster_v2", "cluster ID"),
			}),
			"project_id": nodegroupDocs.String(schema.StringAttribute{
				Optional:   true,
				Computed:   true,
				Validators: []validator.String{schemadoc.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{
					sameProjectID,
					stringplanmodifier.UseStateForUnknown(),
					schemadoc.RequiresReplace(),
				},
			}, projectIDField),
			"pool": nodegroupDocs.Region(),
			"segment": nodegroupDocs.String(schema.StringAttribute{
				Required:      true,
				Validators:    []validator.String{schemadoc.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{schemadoc.RequiresReplace()},
			}, schemadoc.Field{
				Definition: "Pool segment where all nodes of the node group are located. " +
					"For a dedicated node group, it is the location of the dedicated servers, for example, `SPB-2`.",
				Source:  schemadoc.FromDataSource("selectel_dedicated_location_v1", "location of the dedicated servers"),
				Concept: schemadoc.LocationLink("available pool segments", "managed-kubernetes"),
			}),
			"nodes_count": nodegroupDocs.Int64(schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			}, schemadoc.Field{
				Definition: "Number of worker nodes in the node group. Changing this resizes the node group if `enable_autoscale` is false.",
				Behavior:   "Required unless `enable_autoscale` is `true`.",
			}),
			"labels": nodegroupDocs.Map(schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
			}, schemadoc.Field{
				Definition: "List of Kubernetes labels applied to each node in the node group.",
				Behavior:   "Removing the argument removes the labels from the nodes.",
			}),
			"taints": schema.ListNestedAttribute{
				Optional: true,
				MarkdownDescription: "List of Kubernetes taints applied to each node in the node group. Contains a key-value pair and an effect applied for the taint. " +
					"Available effects are `NoSchedule`, `PreferNoSchedule`, and `NoExecute`. Removing the argument removes the taints from the nodes. " +
					"Learn more about [Taints](https://docs.selectel.ru/en/managed-kubernetes/node-groups/add-taints/).",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"key": nodegroupDocs.String(schema.StringAttribute{Required: true}, schemadoc.Field{
							Definition: "Key of the taint.",
						}),
						"value": nodegroupDocs.String(schema.StringAttribute{Required: true}, schemadoc.Field{
							Definition: "Value of the taint.",
						}),
						"effect": nodegroupDocs.String(schema.StringAttribute{
							Required: true,
							Validators: []validator.String{schemadoc.OneOf(
								string(mksclient.NoSchedule), string(mksclient.PreferNoSchedule), string(mksclient.NoExecute),
							)},
						}, schemadoc.Field{
							Definition: "Effect of the taint on the pods that do not tolerate it.",
						}),
					},
				},
			},
			"enable_autoscale": nodegroupDocs.Bool(schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  schemadoc.StaticBool(false),
			}, schemadoc.Field{
				Definition: "Enables or disables autoscaling of the node group.",
				Behavior:   "`autoscale_min_nodes` and `autoscale_max_nodes` must be specified. Dedicated node groups do not support autoscaling.",
				Concept: schemadoc.Link{
					Title: "Autoscaling",
					URL:   "https://docs.selectel.ru/en/managed-kubernetes/node-groups/autoscaling/",
				},
			}),
			"autoscale_min_nodes": nodegroupDocs.Int64(autoscaleLimit, schemadoc.Field{
				Definition: "Minimum number of worker nodes in the node group.",
			}),
			"autoscale_max_nodes": nodegroupDocs.Int64(autoscaleLimit, schemadoc.Field{
				Definition: "Maximum number of worker nodes in the node group.",
			}),
			"user_data": nodegroupDocs.String(replacedString(), schemadoc.Field{
				Definition: "Base64-encoded script that worker nodes run on the first boot.",
				Concept: schemadoc.Link{
					Title: "User data",
					URL:   "https://docs.selectel.ru/en/managed-kubernetes/node-groups/user-data/",
				},
			}),
			"install_nvidia_device_plugin": nodegroupDocs.Bool(replacedBool(), schemadoc.Field{
				Definition: "Enables or disables installation of the NVIDIA Device Plugin and GPU drivers. " +
					"Boolean flag: `true` - for flavors and dedicated servers with GPU enables installation of the NVIDIA Device Plugin and GPU drivers; " +
					"`false` - disables installation of the NVIDIA Device Plugin and GPU drivers.",
				Behavior: "If omitted, the API enables it for a GPU flavor or a dedicated server with a GPU. " +
					"For a cloud node group, if `true`, set `cloud_nodegroup_config.flavor_id` to a GPU flavor instead of `cpus` and `ram_mb`.",
				Concept: schemadoc.Link{
					Title: "manual installation of GPU drivers",
					URL:   "https://docs.selectel.ru/en/managed-kubernetes/node-groups/install-gpu-drivers/",
				},
			}),
			"preemptible": nodegroupDocs.Bool(schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Default:       schemadoc.StaticBool(false),
				PlanModifiers: []planmodifier.Bool{schemadoc.BoolRequiresReplace()},
			}, schemadoc.Field{
				Definition: "Enables or disables the use of preemptible nodes for the node group.",
				Behavior:   "Dedicated node groups cannot be preemptible.",
				Concept: schemadoc.Link{
					Title: "Preemptible node groups",
					URL:   "https://docs.selectel.ru/en/managed-kubernetes/node-groups/preemptible-node-groups/",
				},
			}),
			"cloud_nodegroup_config": nodegroupDocs.Object(schema.SingleNestedAttribute{
				Optional:   true,
				Validators: []validator.Object{blockChoice},
				Attributes: map[string]schema.Attribute{
					"flavor_id": nodegroupDocs.String(schema.StringAttribute{
						Optional:      true,
						Computed:      true,
						Validators:    []validator.String{flavorOrCPUs},
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), schemadoc.RequiresReplace()},
					}, schemadoc.Field{
						Definition: "Unique identifier of an OpenStack flavor for all nodes in the node group.",
						Source:     schemadoc.FromDataSource("selectel_compute_flavor_v2", "flavor ID"),
						Concept: schemadoc.Link{
							Title: "Flavors",
							URL:   "https://docs.selectel.ru/en/managed-kubernetes/node-groups/configurations/",
						},
					}),
					"cpus": nodegroupDocs.Int64(schema.Int64Attribute{
						Optional:      true,
						Validators:    []validator.Int64{flavorOrCPUs, schemadoc.AlsoRequires("cloud_nodegroup_config.ram_mb")},
						PlanModifiers: []planmodifier.Int64{schemadoc.RequiresReplaceInt64()},
					}, schemadoc.Field{
						Definition: "Number of vCPUs for each node.",
						Concept:    configurationsLink,
					}),
					"ram_mb": nodegroupDocs.Int64(schema.Int64Attribute{
						Optional:      true,
						Validators:    []validator.Int64{schemadoc.AlsoRequires("cloud_nodegroup_config.cpus")},
						PlanModifiers: []planmodifier.Int64{schemadoc.RequiresReplaceInt64()},
					}, schemadoc.Field{
						Definition: "Amount of RAM in MB for each node.",
						Concept:    configurationsLink,
					}),
					"volume_gb": nodegroupDocs.Int64(schema.Int64Attribute{
						Optional:      true,
						Computed:      true,
						PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), schemadoc.RequiresReplaceInt64()},
					}, schemadoc.Field{
						Definition: "Volume size in GB for each node. Can be skipped only when `flavor_id` is set and `local_volume` is `true`.",
						Concept:    configurationsLink,
					}),
					"volume_type": nodegroupDocs.String(replacedString(), schemadoc.Field{
						Definition: "Type of an OpenStack Block Storage volume for each node. " +
							"Can be skipped only when `flavor_id` is set and the flavor properties contain additional specifications for a local volume. " +
							"Available volume types are `fast`, `basic`, and `universal`. The format is `<volume_type>.<segment>`, for example, `fast.ru-7a`.",
						Concept: schemadoc.Link{
							Title: "Network volumes",
							URL:   "https://docs.selectel.ru/en/cloud-servers/volumes/about-network-volumes/#network-volume-types",
						},
					}),
					"local_volume": nodegroupDocs.Bool(replacedBool(), schemadoc.Field{
						Definition: "Specifies if nodes use a local volume.",
						Behavior:   "Cannot be used with the flavors that have specifications for a local volume.",
					}),
				},
			}, schemadoc.Field{
				Definition: "Configuration of the cloud servers of the nodes.",
				Behavior:   "Changing any of its arguments creates a new node group.",
			}),
			"dedicated_nodegroup_config": nodegroupDocs.Object(schema.SingleNestedAttribute{
				Optional:   true,
				Validators: []validator.Object{blockChoice},
				Attributes: map[string]schema.Attribute{
					"service_uuid": nodegroupDocs.String(schema.StringAttribute{
						Required:      true,
						PlanModifiers: []planmodifier.String{schemadoc.RequiresReplace()},
					}, schemadoc.Field{
						Definition: "Unique identifier of the dedicated server configuration of the nodes.",
						Source:     schemadoc.FromDataSource("selectel_dedicated_configuration_v1", "configuration ID"),
					}),
					"price_plan_uuid": nodegroupDocs.String(schema.StringAttribute{
						Required:      true,
						PlanModifiers: []planmodifier.String{schemadoc.RequiresReplace()},
					}, schemadoc.Field{
						Definition: "Unique identifier of the price plan of the dedicated servers.",
						Source:     schemadoc.FromDataSource("selectel_dedicated_price_plan_v1", "price plan ID"),
					}),
					"root_size_gb": nodegroupDocs.Int64(schema.Int64Attribute{
						Optional:      true,
						Computed:      true,
						PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), schemadoc.RequiresReplaceInt64()},
					}, schemadoc.Field{
						Definition: "Size of the root partition of each node in GB.",
						Behavior:   "If omitted, the API sets 100.",
					}),
					"create_storage_partition": nodegroupDocs.Bool(replacedBool(), schemadoc.Field{
						Definition: "Specifies if the disk space left after the root partition becomes a storage partition on each node.",
						Behavior:   "If omitted, the API sets `true`.",
					}),
					"currency": nodegroupDocs.String(schema.StringAttribute{
						Optional:      true,
						Validators:    []validator.String{schemadoc.OneOf(string(mksclient.Main), string(mksclient.Bonus))},
						PlanModifiers: []planmodifier.String{schemadoc.RequiresReplace()},
					}, schemadoc.Field{
						Definition: "Balance that pays for the dedicated servers.",
						Behavior:   "If omitted, the API uses `main`.",
					}),
				},
			}, schemadoc.Field{
				Definition: "Configuration of the dedicated servers of the nodes.",
				Behavior:   "Changing any of its arguments creates a new node group.",
			}),
			"cidr": nodegroupDocs.String(schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Validators:    []validator.String{schemadoc.LengthAtLeast(1), schemadoc.AlsoRequires("dedicated_nodegroup_config")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), schemadoc.RequiresReplace()},
			}, schemadoc.Field{
				Definition: "Subnet of the nodes of a dedicated node group in CIDR notation, for example, `10.2.0.0/24`.",
				Behavior:   "If omitted, the API picks a free `/24` subnet.",
			}),
			"nodegroup_type": nodegroupDocs.String(computedString(), schemadoc.Field{
				Definition: "Type of the node group. Available values are `STANDARD`, `GPU`, `DEDICATED`, and `DEDICATED_GPU`.",
			}),
			"status": nodegroupDocs.String(computedString(), schemadoc.Field{
				Definition: "Status of the node group.",
			}),
			"nodes": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "List of nodes in the node group.",
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": nodegroupDocs.String(schema.StringAttribute{Computed: true}, schemadoc.Field{
							Definition: "Unique identifier of the node.",
						}),
						"ip": nodegroupDocs.String(schema.StringAttribute{Computed: true}, schemadoc.Field{
							Definition: "IP address of the node.",
						}),
						"hostname": nodegroupDocs.String(schema.StringAttribute{Computed: true}, schemadoc.Field{
							Definition: "Hostname of the node.",
						}),
					},
				},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": nodegroupTimeoutsBlock(ctx),
		},
	}
}

// nodegroupTimeoutsBlock adds the longer dedicated defaults to the create and update timeouts.
func nodegroupTimeoutsBlock(ctx context.Context) schema.Block {
	block := nodegroupDocs.Timeouts(ctx, nodegroupTimeouts).(schema.SingleNestedBlock)
	dedicatedDefault := strings.TrimSuffix(dedicatedNodegroupTimeout.String(), "0s")
	for _, name := range []string{"create", "update"} {
		attribute := block.Attributes[name].(schema.StringAttribute)
		attribute.MarkdownDescription += " For a dedicated node group, it is `" + dedicatedDefault + "`."
		block.Attributes[name] = attribute
	}

	return block
}
