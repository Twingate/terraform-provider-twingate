package providerdata

import "github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client"

type Config struct {
	RegionalURL string
	Network     string
	URL         string
}

type ProviderData struct {
	Client      *client.Client
	Config      Config
	DefaultTags map[string]string

	// AccessRegistry is shared by every resource configured from this ProviderData.
	AccessRegistry *AccessRegistry
}
