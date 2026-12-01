package blockstorage

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// dataConnection provides the identical configuration boundary to the three
// lookups; each lookup keeps its own schema, model, selection and state write.
type dataConnection struct{ connection }

func (d *dataConnection) Configure(
	_ context.Context,
	req datasource.ConfigureRequest,
	resp *datasource.ConfigureResponse,
) {
	resp.Diagnostics.Append(d.configure(req.ProviderData)...)
}

// matchesFilter applies a schemadoc.DataSource.Filter argument to a value of a
// found object; an omitted filter matches any value.
func matchesFilter(filter types.String, value string) bool {
	return filter.IsNull() || filter.ValueString() == value
}
