package query

import (
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/hasura/go-graphql-client"
)

//nolint:lll
type CreatePostgreSQLResource struct {
	PostgreSQLResourceEntityResponse `graphql:"postgresqlResourceCreate(name: $name, address: $address, gatewayId: $gatewayId, remoteNetworkId: $remoteNetworkId, isVisible: $isVisible, alias: $alias, securityPolicyId: $securityPolicyId, tags: $tags, database: $database, downstream: $downstream, upstream: $upstream, auths: $auths, accessPolicy: $accessPolicy, approvalMode: $approvalMode)"`
}

func (q CreatePostgreSQLResource) IsEmpty() bool {
	return q.Entity == nil
}

func (q CreatePostgreSQLResource) ToModel() *model.PostgreSQLResource {
	if q.Entity == nil {
		return nil
	}

	return q.Entity.ToModel()
}

type PostgreSQLResourceEntityResponse struct {
	Entity *gqlPostgreSQLResource
	OkError
}

type PostgreSQLDownstream struct {
	Port int64
}

type PostgreSQLUpstream struct {
	Port    int64
	TLSMode string
}

// PostgreSQLAuth decodes the `PostgreSQLAuth` union. The API reports the
// concrete type in `__typename`; only the matching fragment is meaningful.
type PostgreSQLAuth struct {
	Typename     string `graphql:"__typename"`
	PasswordAuth struct {
		User       string
		Credential string
	} `graphql:"... on PostgreSQLPasswordAuth"`
	AWSIAMAuth struct {
		User          string
		Region        string
		AssumeRoleArn *string
	} `graphql:"... on PostgreSQLAWSIAMAuth"`
	GCPIAMAuth struct {
		ImpersonateServiceAccount string
	} `graphql:"... on PostgreSQLGCPIAMAuth"`
}

const (
	postgreSQLPasswordAuthType = "PostgreSQLPasswordAuth" //nolint:gosec // GraphQL type name, not a credential
	postgreSQLAWSIAMAuthType   = "PostgreSQLAWSIAMAuth"
	postgreSQLGCPIAMAuthType   = "PostgreSQLGCPIAMAuth"
)

func (a PostgreSQLAuth) ToModel() *model.PostgreSQLAuth {
	switch a.Typename {
	case postgreSQLPasswordAuthType:
		return &model.PostgreSQLAuth{Password: &model.PostgreSQLPasswordAuth{
			User:       a.PasswordAuth.User,
			Credential: a.PasswordAuth.Credential,
		}}
	case postgreSQLAWSIAMAuthType:
		return &model.PostgreSQLAuth{AWSIAM: &model.PostgreSQLAWSIAMAuth{
			User:          a.AWSIAMAuth.User,
			Region:        a.AWSIAMAuth.Region,
			AssumeRoleARN: optionalStringPointer(a.AWSIAMAuth.AssumeRoleArn),
		}}
	case postgreSQLGCPIAMAuthType:
		return &model.PostgreSQLAuth{GCPIAM: &model.PostgreSQLGCPIAMAuth{
			ImpersonateServiceAccount: a.GCPIAMAuth.ImpersonateServiceAccount,
		}}
	}

	return nil
}

// optionalStringPointer maps an empty string to nil, so an unset optional
// field reads back as null whether the API returns null or "".
func optionalStringPointer(str *string) *string {
	if str == nil {
		return nil
	}

	return optionalString(*str)
}

// postgreSQLAuthsToModel drops auth types this provider version does not know,
// rather than failing the whole read.
func postgreSQLAuthsToModel(auths []PostgreSQLAuth) []model.PostgreSQLAuth {
	res := make([]model.PostgreSQLAuth, 0, len(auths))

	for _, auth := range auths {
		if m := auth.ToModel(); m != nil {
			res = append(res, *m)
		}
	}

	return res
}

type gqlPostgreSQLResource struct {
	IDName
	Address struct {
		Value string
	}
	RemoteNetwork struct {
		ID graphql.ID
	}
	Gateway struct {
		ID graphql.ID
	}
	IsVisible      bool
	Alias          string
	SecurityPolicy *gqlSecurityPolicy
	Tags           []Tag
	ApprovalMode   string
	AccessPolicy   *AccessPolicy
	Database       string
	Downstream     PostgreSQLDownstream
	Upstream       PostgreSQLUpstream
	Auths          []PostgreSQLAuth
}

func (g gqlPostgreSQLResource) ToModel() *model.PostgreSQLResource {
	return &model.PostgreSQLResource{
		ID:               string(g.ID),
		Name:             g.Name,
		Address:          g.Address.Value,
		GatewayID:        string(g.Gateway.ID),
		RemoteNetworkID:  string(g.RemoteNetwork.ID),
		IsVisible:        &g.IsVisible,
		Alias:            optionalString(g.Alias),
		SecurityPolicyID: securityPolicyID(g.SecurityPolicy),
		Tags:             tagsToModel(g.Tags),
		Database:         g.Database,
		Downstream:       model.PostgreSQLDownstream{Port: g.Downstream.Port},
		Upstream:         model.PostgreSQLUpstream{Port: g.Upstream.Port, TLSMode: g.Upstream.TLSMode},
		Auths:            postgreSQLAuthsToModel(g.Auths),
		AccessPolicy:     accessPolicyToModel(g.AccessPolicy, &g.ApprovalMode),
	}
}
