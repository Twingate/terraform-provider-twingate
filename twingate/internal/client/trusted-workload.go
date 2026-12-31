package client

import (
	"context"
	"errors"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client/query"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
)

func (client *Client) CreateTrustedWorkload(ctx context.Context, workload *model.TrustedWorkload) (*model.TrustedWorkload, error) {
	opr := resourceTrustedWorkload.create()

	if workload == nil || workload.Name == "" {
		return nil, opr.apiError(ErrGraphqlNameIsEmpty)
	}

	variables := newVars(
		gqlVar(workload.Name, "name"),
		gqlID(workload.IssuerID, "issuerId"),
		gqlIDs(workload.ServiceAccountIDs, "principalIds"),
		gqlVar(query.NewClaimRequirementInputs(workload.Claims.ClaimRequirements()), "claimRequirements"),
	)

	response := query.CreateTrustedWorkload{}
	if err := client.mutate(ctx, &response, variables, opr, attr{name: workload.Name}); err != nil {
		return nil, err
	}

	return response.ToModel(), nil
}

func (client *Client) ReadTrustedWorkload(ctx context.Context, workloadID string) (*model.TrustedWorkload, error) {
	opr := resourceTrustedWorkload.read()

	if workloadID == "" {
		return nil, opr.apiError(ErrGraphqlIDIsEmpty)
	}

	response := query.ReadTrustedWorkload{}
	if err := client.query(ctx, &response, newVars(gqlID(workloadID)), opr, attr{id: workloadID}); err != nil {
		return nil, err
	}

	return response.ToModel(), nil
}

// ReadTrustedWorkloads returns all trusted workloads matching both the exact name and the issuer type,
// empty values are not used for filtering.
func (client *Client) ReadTrustedWorkloads(ctx context.Context, name, issuerType string) ([]*model.TrustedWorkload, error) {
	opr := resourceTrustedWorkload.read().withCustomName("readTrustedWorkloads")

	variables := newVars(
		gqlVar(query.NewTrustedWorkloadFilterInput(name, issuerType), "filter"),
		cursor(query.CursorTrustedWorkloads),
		pageLimit(client.pageLimit),
	)

	response := query.ReadTrustedWorkloads{}
	if err := client.query(ctx, &response, variables, opr, attr{id: "All"}); err != nil {
		if errors.Is(err, ErrGraphqlResultIsEmpty) {
			return nil, nil
		}

		return nil, err
	}

	if err := response.FetchPages(ctx, client.readTrustedWorkloadsAfter, variables); err != nil {
		return nil, err //nolint
	}

	return response.ToModel(), nil
}

func (client *Client) readTrustedWorkloadsAfter(ctx context.Context, variables map[string]any, cursor string) (*query.PaginatedResource[*query.TrustedWorkloadEdge], error) {
	opr := resourceTrustedWorkload.read().withCustomName("readTrustedWorkloadsAfter")

	variables[query.CursorTrustedWorkloads] = cursor

	response := query.ReadTrustedWorkloads{}
	if err := client.query(ctx, &response, variables, opr, attr{id: "All"}); err != nil {
		return nil, err
	}

	return &response.PaginatedResource, nil
}

// UpdateTrustedWorkload replaces all fields of the workload except its issuer, which can't be changed.
func (client *Client) UpdateTrustedWorkload(ctx context.Context, workload *model.TrustedWorkload) (*model.TrustedWorkload, error) {
	opr := resourceTrustedWorkload.update()

	if workload == nil || workload.ID == "" {
		return nil, opr.apiError(ErrGraphqlIDIsEmpty)
	}

	if workload.Name == "" {
		return nil, opr.apiError(ErrGraphqlNameIsEmpty)
	}

	variables := newVars(
		gqlID(workload.ID),
		gqlVar(workload.Name, "name"),
		gqlIDs(workload.ServiceAccountIDs, "principalIds"),
		gqlVar(query.NewClaimRequirementInputs(workload.Claims.ClaimRequirements()), "claimRequirements"),
	)

	response := query.UpdateTrustedWorkload{}
	if err := client.mutate(ctx, &response, variables, opr, attr{id: workload.ID}); err != nil {
		return nil, err
	}

	return response.ToModel(), nil
}

func (client *Client) DeleteTrustedWorkload(ctx context.Context, workloadID string) error {
	opr := resourceTrustedWorkload.delete()

	if workloadID == "" {
		return opr.apiError(ErrGraphqlIDIsEmpty)
	}

	response := query.DeleteTrustedWorkload{}

	return client.mutate(ctx, &response, newVars(gqlID(workloadID)), opr, attr{id: workloadID})
}
