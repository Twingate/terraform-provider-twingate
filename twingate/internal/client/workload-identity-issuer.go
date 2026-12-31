package client

import (
	"context"
	"errors"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client/query"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
)

func (client *Client) CreateWorkloadIdentityIssuer(ctx context.Context, issuer *model.WorkloadIdentityIssuer) (*model.WorkloadIdentityIssuer, error) {
	opr := resourceWorkloadIdentityIssuer.create()

	if issuer == nil || issuer.Name == "" {
		return nil, opr.apiError(ErrGraphqlNameIsEmpty)
	}

	variables := newVars(
		gqlVar(issuer.Name, "name"),
		gqlVar(query.WIFIssuerType(issuer.Type), "type"),
		gqlVar(query.NewClaimRequirementInputs(issuer.ClaimRequirements()), "claimRequirements"),
	)

	response := query.CreateWorkloadIdentityIssuer{}
	if err := client.mutate(ctx, &response, variables, opr, attr{name: issuer.Name}); err != nil {
		return nil, err
	}

	return response.ToModel(), nil
}

func (client *Client) ReadWorkloadIdentityIssuer(ctx context.Context, issuerID string) (*model.WorkloadIdentityIssuer, error) {
	opr := resourceWorkloadIdentityIssuer.read()

	if issuerID == "" {
		return nil, opr.apiError(ErrGraphqlIDIsEmpty)
	}

	response := query.ReadWorkloadIdentityIssuer{}
	if err := client.query(ctx, &response, newVars(gqlID(issuerID)), opr, attr{id: issuerID}); err != nil {
		return nil, err
	}

	return response.ToModel(), nil
}

// ReadWorkloadIdentityIssuers returns all workload identity issuers matching both the exact name and the issuer type,
// empty values are not used for filtering.
func (client *Client) ReadWorkloadIdentityIssuers(ctx context.Context, name, issuerType string) ([]*model.WorkloadIdentityIssuer, error) {
	opr := resourceWorkloadIdentityIssuer.read().withCustomName("readWorkloadIdentityIssuers")

	variables := newVars(
		gqlVar(query.NewWIFIssuerFilterInput(name, issuerType), "filter"),
		cursor(query.CursorWorkloadIdentityIssuers),
		pageLimit(client.pageLimit),
	)

	response := query.ReadWorkloadIdentityIssuers{}
	if err := client.query(ctx, &response, variables, opr, attr{id: "All"}); err != nil {
		if errors.Is(err, ErrGraphqlResultIsEmpty) {
			return nil, nil
		}

		return nil, err
	}

	if err := response.FetchPages(ctx, client.readWorkloadIdentityIssuersAfter, variables); err != nil {
		return nil, err //nolint
	}

	return response.ToModel(), nil
}

func (client *Client) readWorkloadIdentityIssuersAfter(ctx context.Context, variables map[string]any, cursor string) (*query.PaginatedResource[*query.WorkloadIdentityIssuerEdge], error) {
	opr := resourceWorkloadIdentityIssuer.read().withCustomName("readWorkloadIdentityIssuersAfter")

	variables[query.CursorWorkloadIdentityIssuers] = cursor

	response := query.ReadWorkloadIdentityIssuers{}
	if err := client.query(ctx, &response, variables, opr, attr{id: "All"}); err != nil {
		return nil, err
	}

	return &response.PaginatedResource, nil
}

// UpdateWorkloadIdentityIssuer renames the issuer, other fields can't be changed.
func (client *Client) UpdateWorkloadIdentityIssuer(ctx context.Context, issuerID, name string) (*model.WorkloadIdentityIssuer, error) {
	opr := resourceWorkloadIdentityIssuer.update()

	if issuerID == "" {
		return nil, opr.apiError(ErrGraphqlIDIsEmpty)
	}

	if name == "" {
		return nil, opr.apiError(ErrGraphqlNameIsEmpty)
	}

	variables := newVars(gqlID(issuerID), gqlVar(name, "name"))

	response := query.UpdateWorkloadIdentityIssuer{}
	if err := client.mutate(ctx, &response, variables, opr, attr{id: issuerID}); err != nil {
		return nil, err
	}

	return response.ToModel(), nil
}

func (client *Client) DeleteWorkloadIdentityIssuer(ctx context.Context, issuerID string) error {
	opr := resourceWorkloadIdentityIssuer.delete()

	if issuerID == "" {
		return opr.apiError(ErrGraphqlIDIsEmpty)
	}

	response := query.DeleteWorkloadIdentityIssuer{}

	return client.mutate(ctx, &response, newVars(gqlID(issuerID)), opr, attr{id: issuerID})
}
