package sweepers

import (
	"context"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/resource"
	sdk "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func init() {
	sdk.AddTestSweepers(resource.TwingateWorkloadIdentityIssuer, &sdk.Sweeper{
		Name: resource.TwingateWorkloadIdentityIssuer,
		// an issuer can't be deleted before its workloads
		Dependencies: []string{resource.TwingateTrustedWorkload},
		F: newTestSweeper(resource.TwingateWorkloadIdentityIssuer,
			func(providerClient *client.Client, ctx context.Context) ([]Resource, error) {
				resources, err := providerClient.ReadWorkloadIdentityIssuers(ctx, "", "")
				if err != nil {
					return nil, err
				}

				items := make([]Resource, 0, len(resources))
				for _, r := range resources {
					items = append(items, r)
				}
				return items, nil
			},
			func(providerClient *client.Client, ctx context.Context, id string) error {
				return providerClient.DeleteWorkloadIdentityIssuer(ctx, id)
			},
		),
	})
}
