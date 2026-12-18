package data

import "github.com/project-kessel/inventory-api/internal/config/relations/spicedb"

// SpiceDBConfig holds configuration for creating a SpiceDB repository
type SpiceDBConfig struct {
	Endpoint        string
	Token           string
	TokenFile       string
	SchemaFile      string
	UseTLS          bool
	FullyConsistent bool
}

// NewSpiceDBConfigFromCompleted builds a SpiceDBConfig from a completed spicedb config.
func NewSpiceDBConfigFromCompleted(c spicedb.CompletedConfig) *SpiceDBConfig {
	return &SpiceDBConfig{
		Endpoint:        c.Endpoint,
		Token:           c.Token,
		TokenFile:       c.TokenFile,
		SchemaFile:      c.SchemaFile,
		UseTLS:          c.UseTLS,
		FullyConsistent: c.FullyConsistent,
	}
}
