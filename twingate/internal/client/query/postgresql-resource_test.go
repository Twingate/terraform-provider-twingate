package query

import (
	"testing"

	"github.com/hasura/go-graphql-client"
	"github.com/stretchr/testify/assert"
)

func TestPostgreSQLResourceQueriesIsEmptyAndToModel(t *testing.T) {
	entity := &gqlPostgreSQLResource{gqlPAMResource: gqlPAMResource{gqlBaseResource: gqlBaseResource{IDName: IDName{ID: graphql.ID("pg-1")}}}}

	assert.True(t, CreatePostgreSQLResource{}.IsEmpty())
	assert.Nil(t, CreatePostgreSQLResource{}.ToModel())
	assert.False(t, CreatePostgreSQLResource{PostgreSQLResourceEntityResponse{Entity: entity}}.IsEmpty())
	assert.Equal(t, "pg-1", CreatePostgreSQLResource{PostgreSQLResourceEntityResponse{Entity: entity}}.ToModel().ID)

	assert.True(t, UpdatePostgreSQLResource{}.IsEmpty())
	assert.Nil(t, UpdatePostgreSQLResource{}.ToModel())
	assert.False(t, UpdatePostgreSQLResource{PostgreSQLResourceEntityResponse{Entity: entity}}.IsEmpty())
	assert.Equal(t, "pg-1", UpdatePostgreSQLResource{PostgreSQLResourceEntityResponse{Entity: entity}}.ToModel().ID)

	assert.True(t, ReadPostgreSQLResource{}.IsEmpty())

	res, err := ReadPostgreSQLResource{}.ToModel()
	assert.NoError(t, err)
	assert.Nil(t, res)
}

func TestPostgreSQLAuthToModel(t *testing.T) {
	assert.Nil(t, PostgreSQLAuth{Typename: "PostgreSQLFutureAuth"}.ToModel())

	empty := ""
	auth := PostgreSQLAuth{Typename: postgreSQLAWSIAMAuthType}
	auth.AWSIAMAuth.AssumeRoleArn = &empty

	m := auth.ToModel()
	assert.NotNil(t, m.AWSIAM)
	assert.Nil(t, m.AWSIAM.AssumeRoleARN, "an empty role ARN reads back as null")
}
