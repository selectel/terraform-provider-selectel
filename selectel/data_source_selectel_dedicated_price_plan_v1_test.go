package selectel

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	dedicated "github.com/selectel/dedicated-go/v2/pkg/v2"
	"github.com/stretchr/testify/assert"
)

func TestAccDedicatedPricePlanV1Basic(t *testing.T) {
	pricePlanName := "1 day"

	resource.Test(t, resource.TestCase{
		PreCheck:          func() { testAccSelectelPreCheck(t) },
		ProviderFactories: testAccProviders,
		Steps: []resource.TestStep{
			{
				Config: testAccDedicatedPricePlanV1Basic(pricePlanName),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("data.selectel_dedicated_price_plan_v1.price_plan_tf_acc_test_1", "price_plans.0.name", pricePlanName),
					resource.TestCheckResourceAttrSet("data.selectel_dedicated_price_plan_v1.price_plan_tf_acc_test_1", "price_plans.0.id"),
				),
			},
		},
	})
}

func testAccDedicatedPricePlanV1Basic(pricePlanName string) string {
	return fmt.Sprintf(`
data "selectel_dedicated_price_plan_v1" "price_plan_tf_acc_test_1" {
  filter {
    name = "%s"
  }
}
`, pricePlanName)
}

func TestFilterDedicatedPricePlans(t *testing.T) {
	day := &dedicated.PricePlan{UUID: "plan-1", Name: "1 day"}
	month := &dedicated.PricePlan{UUID: "plan-2", Name: "1 month"}
	twelveMonths := &dedicated.PricePlan{UUID: "plan-3", Name: "12 months • monthly payment"}
	plans := dedicated.PricePlans{day, month, twelveMonths}

	testCases := []struct {
		name     string
		filter   dedicatedPricePlansFilter
		expected dedicated.PricePlans
	}{
		{
			name:     "Empty filter returns all",
			filter:   dedicatedPricePlansFilter{},
			expected: plans,
		},
		{
			name:     "Exact name match",
			filter:   dedicatedPricePlansFilter{name: "1 month"},
			expected: dedicated.PricePlans{month},
		},
		{
			name:     "Non-matching filter",
			filter:   dedicatedPricePlansFilter{name: "NONEXISTENT"},
			expected: nil,
		},
		{
			name:     "Name prefix is not a match",
			filter:   dedicatedPricePlansFilter{name: "12 months"},
			expected: nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, filterDedicatedPricePlans(plans, tc.filter))
		})
	}
}
