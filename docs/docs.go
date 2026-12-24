// Package docs holds the documentation of the remote API: one text for the
// panel's own page (web/src imports the same files), for /papi/v1/docs and
// for reading on GitHub.
package docs

import _ "embed"

// APIHost stands for the panel's address in both files; whoever serves
// them puts the real one in.
const APIHost = "PANEL_HOST"

//go:embed api.md
var API string

//go:embed openapi.json
var OpenAPI string
