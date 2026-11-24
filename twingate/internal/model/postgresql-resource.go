package model

import "strings"

const (
	DefaultPostgreSQLDatabase = "postgres"
	DefaultPostgreSQLPort     = 5432

	// MaxPostgreSQLAuths is the number of auths entries the API accepts today.
	MaxPostgreSQLAuths = 1

	// GCPServiceAccountSuffix is the domain every GCP service account email ends in.
	GCPServiceAccountSuffix = ".gserviceaccount.com"
)

type PostgreSQLDownstream struct {
	Port int64
}

type PostgreSQLUpstream struct {
	Port    int64
	TLSMode string
}

type PostgreSQLPasswordAuth struct {
	User       string
	Credential string
}

type PostgreSQLAWSIAMAuth struct {
	User          string
	Region        string
	AssumeRoleARN *string
}

type PostgreSQLGCPIAMAuth struct {
	ImpersonateServiceAccount string
}

// PostgreSQLAuth holds exactly one of the three authentication methods.
type PostgreSQLAuth struct {
	Password *PostgreSQLPasswordAuth
	AWSIAM   *PostgreSQLAWSIAMAuth
	GCPIAM   *PostgreSQLGCPIAMAuth
}

// IsIAM reports whether the auth signs in with a cloud IAM token, which the
// API only accepts over a verified TLS upstream connection.
func (a PostgreSQLAuth) IsIAM() bool {
	return a.AWSIAM != nil || a.GCPIAM != nil
}

// DatabaseUser returns the database user the Gateway connects as. A GCP IAM
// user is the service account email without the `.gserviceaccount.com` suffix.
func (a PostgreSQLAuth) DatabaseUser() string {
	switch {
	case a.Password != nil:
		return a.Password.User
	case a.AWSIAM != nil:
		return a.AWSIAM.User
	case a.GCPIAM != nil:
		return strings.TrimSuffix(a.GCPIAM.ImpersonateServiceAccount, GCPServiceAccountSuffix)
	}

	return ""
}

type PostgreSQLResource struct {
	ID               string
	Name             string
	Address          string
	GatewayID        string
	RemoteNetworkID  string
	IsVisible        *bool
	Alias            *string
	SecurityPolicyID *string
	Tags             map[string]string
	Database         string
	Downstream       PostgreSQLDownstream
	Upstream         PostgreSQLUpstream
	Auths            []PostgreSQLAuth
	AccessPolicy     *AccessPolicy
	GroupsAccess     []AccessGroup
}

func (r PostgreSQLResource) GetID() string {
	return r.ID
}

func (r PostgreSQLResource) GetName() string {
	return r.Name
}
