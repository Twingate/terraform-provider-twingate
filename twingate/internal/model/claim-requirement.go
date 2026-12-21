package model

import "slices"

const (
	ClaimOperatorEquals     = "EQUALS"
	ClaimOperatorStartsWith = "STARTS_WITH"
	ClaimOperatorEndsWith   = "ENDS_WITH"
	ClaimOperatorContains   = "CONTAINS"
	ClaimOperatorExists     = "EXISTS"
)

//nolint:gochecknoglobals
var ClaimOperators = []string{
	ClaimOperatorEquals,
	ClaimOperatorStartsWith,
	ClaimOperatorEndsWith,
	ClaimOperatorContains,
	ClaimOperatorExists,
}

// ClaimRequirement is a condition on a single claim of an OIDC token.
// Path addresses a potentially nested claim.
type ClaimRequirement struct {
	Path     []string
	Operator string
	Values   []string
}

func equalsClaim(claim string, values ...string) ClaimRequirement {
	return ClaimRequirement{
		Path:     []string{claim},
		Operator: ClaimOperatorEquals,
		Values:   values,
	}
}

// IsEquals reports whether the requirement is an EQUALS condition on one of the given top level claims.
func (c ClaimRequirement) IsEquals(claims ...string) bool {
	return c.Operator == ClaimOperatorEquals && len(c.Path) == 1 && slices.Contains(claims, c.Path[0])
}
