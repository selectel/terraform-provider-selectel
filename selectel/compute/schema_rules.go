package compute

import (
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

// serverLocation is the cloud servers section of the product availability page.
const serverLocation = "cloud-servers"

var serverGroupDocs = schemadoc.Resource{Name: "placement group", Location: serverLocation}

// serverIDField describes an argument that takes the ID of a cloud server.
var serverIDField = schemadoc.Field{
	Definition: "Unique identifier of the cloud server.",
	Source:     schemadoc.FromResource("selectel_compute_instance_v2", "cloud server ID"),
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

const placementGroupsDocs = "https://docs.selectel.ru/en/cloud-servers/placement-groups/about-placement-groups/"

const (
	policyAntiAffinity     = "anti-affinity"
	policySoftAntiAffinity = "soft-anti-affinity"
)

// objectAsOptions decodes a known object of the plan or the state.
var objectAsOptions = basetypes.ObjectAsOptions{}
