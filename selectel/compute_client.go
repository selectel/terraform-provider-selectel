package selectel

import (
	"context"

	compute "github.com/selectel/compute-go/pkg/v1"
	vpc "github.com/selectel/vpc-go/pkg/v2"
)

// ComputeDefaults supplies the scope for imports.
func (c *Config) ComputeDefaults() (string, string) { return c.ProjectID, c.Region }

// ComputeClient authenticates for each operation. compute-go takes a token
// string that it cannot renew, so the cached selvpc client is not reused.
func (c *Config) ComputeClient(ctx context.Context, projectID, region string) (*compute.Client, error) {
	endpoint, token, err := c.projectEndpoint(ctx, projectID, region, Compute)
	if err != nil {
		return nil, err
	}

	return compute.NewClient(compute.Config{Endpoint: endpoint, Token: token, UserAgent: c.UserAgent})
}

// VPCClient gives the compute resources the network client of the project.
func (c *Config) VPCClient(_ context.Context, projectID, region string) (*vpc.Client, error) {
	return vpcV2Client(c, projectID, region)
}
