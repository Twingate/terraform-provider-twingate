package client

import (
	"context"
	"errors"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client/query"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
)

// PostgreSQLDownstreamInput and the input types below must keep their names in
// sync with the GraphQL schema: the client derives the variable type from the Go type name,
// so a rename silently produces an invalid query.
type PostgreSQLDownstreamInput struct {
	Port int64 `json:"port"`
}

type PostgreSQLUpstreamInput struct {
	Port    int64  `json:"port"`
	TLSMode string `json:"tlsMode,omitempty"`
}

type PostgreSQLPasswordAuthInput struct {
	User       string `json:"user"`
	Credential string `json:"credential"`
}

type PostgreSQLAWSIAMAuthInput struct {
	User          string  `json:"user"`
	Region        string  `json:"region"`
	AssumeRoleArn *string `json:"assumeRoleArn"`
}

type PostgreSQLGCPIAMAuthInput struct {
	ImpersonateServiceAccount string `json:"impersonateServiceAccount"`
}

// PostgreSQLAuthInput is a oneOf input: exactly one field is set and the
// others are omitted.
type PostgreSQLAuthInput struct {
	Password *PostgreSQLPasswordAuthInput `json:"password,omitempty"`
	AWSIAM   *PostgreSQLAWSIAMAuthInput   `json:"awsIam,omitempty"`
	GCPIAM   *PostgreSQLGCPIAMAuthInput   `json:"gcpIam,omitempty"`
}

func newPostgreSQLAuthInputs(auths []model.PostgreSQLAuth) []PostgreSQLAuthInput {
	inputs := make([]PostgreSQLAuthInput, 0, len(auths))

	for _, auth := range auths {
		var input PostgreSQLAuthInput

		switch {
		case auth.Password != nil:
			input.Password = &PostgreSQLPasswordAuthInput{
				User:       auth.Password.User,
				Credential: auth.Password.Credential,
			}
		case auth.AWSIAM != nil:
			input.AWSIAM = &PostgreSQLAWSIAMAuthInput{
				User:          auth.AWSIAM.User,
				Region:        auth.AWSIAM.Region,
				AssumeRoleArn: auth.AWSIAM.AssumeRoleARN,
			}
		case auth.GCPIAM != nil:
			input.GCPIAM = &PostgreSQLGCPIAMAuthInput{
				ImpersonateServiceAccount: auth.GCPIAM.ImpersonateServiceAccount,
			}
		default:
			continue
		}

		inputs = append(inputs, input)
	}

	return inputs
}

func newPostgreSQLResourceVars(res *model.PostgreSQLResource) []gqlVarOption {
	return []gqlVarOption{
		gqlVar(res.Name, "name"),
		gqlVar(res.Address, "address"),
		gqlID(res.GatewayID, "gatewayId"),
		gqlID(res.RemoteNetworkID, "remoteNetworkId"),
		gqlNullable(res.IsVisible, "isVisible"),
		gqlNullable(res.Alias, "alias"),
		gqlNullableID(res.SecurityPolicyID, "securityPolicyId"),
		gqlVar(newTagInputs(res.Tags), "tags"),
		gqlVar(res.Database, "database"),
		gqlVar(PostgreSQLDownstreamInput{Port: res.Downstream.Port}, "downstream"),
		gqlVar(PostgreSQLUpstreamInput{Port: res.Upstream.Port, TLSMode: res.Upstream.TLSMode}, "upstream"),
		gqlVar(newPostgreSQLAuthInputs(res.Auths), "auths"),
		gqlVar(NewAccessPolicyInput(res.AccessPolicy), "accessPolicy"),
		gqlVar(NewAccessApprovalMode(res.AccessPolicy), "approvalMode"),
	}
}

func (client *Client) CreatePostgreSQLResource(ctx context.Context, input *model.PostgreSQLResource) (*model.PostgreSQLResource, error) {
	opr := resourcePostgreSQLResource.create()

	variables := newVars(newPostgreSQLResourceVars(input)...)

	response := query.CreatePostgreSQLResource{}

	if err := client.mutate(ctx, &response, variables, opr, attr{name: input.Name}); err != nil {
		return nil, err
	}

	// client.mutate already fails with ErrGraphqlResultIsEmpty when the payload
	// entity is missing, so ToModel never returns nil here.
	res := response.ToModel()

	if len(input.GroupsAccess) > 0 {
		if err := client.AddResourceAccess(ctx, res.ID, convertGroupsToAccessInput(input.GroupsAccess)); err != nil {
			return nil, err
		}
	}

	res.GroupsAccess = input.GroupsAccess

	return res, nil
}

func (client *Client) ReadPostgreSQLResource(ctx context.Context, resourceID string) (*model.PostgreSQLResource, error) {
	opr := resourcePostgreSQLResource.read()

	if resourceID == "" {
		return nil, opr.apiError(ErrGraphqlIDIsEmpty)
	}

	variables := newVars(
		gqlID(resourceID),
		cursor(query.CursorAccess),
		pageLimit(client.pageLimit),
	)
	response := query.ReadPostgreSQLResource{}

	if err := client.query(ctx, &response, variables, opr, attr{id: resourceID}); err != nil {
		return nil, err
	}

	if err := response.Resource.Access.FetchPages(withOperationCtx(ctx, opr), client.readPostgreSQLResourceAccessAfter, newVars(gqlID(resourceID))); err != nil {
		return nil, err //nolint
	}

	return response.ToModel() //nolint:wrapcheck
}

func (client *Client) readPostgreSQLResourceAccessAfter(ctx context.Context, variables map[string]any, cursor string) (*query.PaginatedResource[*query.AccessEdge], error) {
	opr := resourcePostgreSQLResource.read().withCustomName("readPostgreSQLResourceAccessAfter")

	variables[query.CursorAccess] = cursor
	pageLimit(client.pageLimit)(variables)

	response := query.ReadPostgreSQLResource{}
	if err := client.query(ctx, &response, variables, opr, attr{}); err != nil {
		return nil, err
	}

	return &response.Resource.Access.PaginatedResource, nil
}

func (client *Client) UpdatePostgreSQLResource(ctx context.Context, input *model.PostgreSQLResource) (*model.PostgreSQLResource, error) {
	opr := resourcePostgreSQLResource.update()

	if input.ID == "" {
		return nil, opr.apiError(ErrGraphqlIDIsEmpty)
	}

	variables := newVars(append(
		[]gqlVarOption{gqlID(input.ID)},
		newPostgreSQLResourceVars(input)...,
	)...)

	response := query.UpdatePostgreSQLResource{}

	if err := client.mutate(ctx, &response, variables, opr, attr{id: input.ID}); err != nil {
		return nil, err
	}

	res := response.ToModel()

	res.GroupsAccess = input.GroupsAccess

	return res, nil
}

func (client *Client) ReadPostgreSQLResources(ctx context.Context) ([]*model.PostgreSQLResource, error) {
	opr := resourcePostgreSQLResource.read().withCustomName("readPostgreSQLResources")

	variables := newVars(
		cursor(query.CursorResources),
		pageLimit(client.pageLimit),
	)

	response := query.ReadShallowResourcesWithType{}
	if err := client.query(ctx, &response, variables, opr, attr{id: "All"}); err != nil && !errors.Is(err, ErrGraphqlResultIsEmpty) {
		return nil, err
	}

	if err := response.FetchPages(withOperationCtx(ctx, opr), client.readShallowResourcesWithTypeAfter, variables); err != nil {
		return nil, err //nolint
	}

	return utils.FilterMap(response.Edges,
		func(edge *query.ShallowResourceEdge) bool {
			return edge.Node.Type == "PostgreSQLResource"
		},
		func(edge *query.ShallowResourceEdge) *model.PostgreSQLResource {
			return &model.PostgreSQLResource{
				ID:   string(edge.Node.ID),
				Name: edge.Node.Name,
			}
		}), nil
}

func (client *Client) DeletePostgreSQLResource(ctx context.Context, resourceID string) error {
	opr := resourcePostgreSQLResource.delete()

	if resourceID == "" {
		return opr.apiError(ErrGraphqlIDIsEmpty)
	}

	response := query.DeleteResource{}

	return client.mutate(ctx, &response, newVars(gqlID(resourceID)), opr, attr{id: resourceID})
}
