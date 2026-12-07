package selectel

import (
	"context"
	"log"
	"slices"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	dedicated "github.com/selectel/dedicated-go/v2/pkg/v2"
)

func dataSourceDedicatedPricePlanV1() *schema.Resource {
	return &schema.Resource{
		ReadContext: dataSourceDedicatedPricePlanV1Read,
		Schema: map[string]*schema.Schema{
			"filter": {
				Type:     schema.TypeSet,
				Optional: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"name": {
							Type:     schema.TypeString,
							Optional: true,
						},
					},
				},
			},
			// computed
			"price_plans": {
				Type:     schema.TypeList,
				Computed: true,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"id": {
							Type:     schema.TypeString,
							Computed: true,
						},
						"name": {
							Type:     schema.TypeString,
							Computed: true,
						},
					},
				},
			},
		},
	}
}

func dataSourceDedicatedPricePlanV1Read(ctx context.Context, d *schema.ResourceData, meta any) diag.Diagnostics {
	dsClient, diagErr := getDedicatedClient(d, meta, false)
	if diagErr != nil {
		return diagErr
	}

	filter := expandDedicatedPricePlansSearchFilter(d)

	log.Print(msgGet(objectPricePlan, filter.name))

	pricePlans, _, err := dsClient.PricePlans(ctx)
	if err != nil {
		return diag.FromErr(errGettingObjects(objectPricePlan, err))
	}

	filteredPricePlans := filterDedicatedPricePlans(pricePlans, filter)

	pricePlansFlatten := flattenDedicatedPricePlans(filteredPricePlans)
	err = d.Set("price_plans", pricePlansFlatten)
	if err != nil {
		return diag.FromErr(err)
	}

	ids := make([]string, 0, len(filteredPricePlans))
	for _, e := range filteredPricePlans {
		ids = append(ids, e.UUID)
	}

	slices.Sort(ids)

	checksum, err := stringListChecksum(ids)
	if err != nil {
		return diag.FromErr(err)
	}

	d.SetId(checksum)

	return nil
}

type dedicatedPricePlansFilter struct {
	name string
}

func expandDedicatedPricePlansSearchFilter(d *schema.ResourceData) dedicatedPricePlansFilter {
	filter := dedicatedPricePlansFilter{}

	filterSet, ok := d.Get("filter").(*schema.Set)
	if !ok {
		return filter
	}

	if filterSet.Len() == 0 {
		return filter
	}

	resourceFilterMap := filterSet.List()[0].(map[string]any)

	name, ok := resourceFilterMap["name"]
	if ok {
		filter.name = name.(string)
	}

	return filter
}

func filterDedicatedPricePlans(list dedicated.PricePlans, filter dedicatedPricePlansFilter) dedicated.PricePlans {
	var filtered dedicated.PricePlans
	for _, entry := range list {
		if filter.name == "" || entry.Name == filter.name {
			filtered = append(filtered, entry)
		}
	}

	return filtered
}

func flattenDedicatedPricePlans(list dedicated.PricePlans) []any {
	res := make([]any, len(list))
	for i, e := range list {
		sMap := make(map[string]any)
		sMap["id"] = e.UUID
		sMap["name"] = e.Name

		res[i] = sMap
	}

	return res
}
