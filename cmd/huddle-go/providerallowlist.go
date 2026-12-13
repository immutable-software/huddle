package main

import (
	"net/http"

	"github.com/andrewmyhre/huddle/server"
)

// registerProviderAllowlist registers the private provider allowlist routes
// (IMM-3318): the install-admin setting that replaced
// HUDDLE_PROVIDER_PRIVATE_CIDRS and HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS. The
// global Admin's, under the install providers' rights.
func registerProviderAllowlist(router *server.Router, a *server.ProviderAllowlistAPI) error {
	tags := []string{"admin", "providers"}
	if err := server.Register(router, server.Operation{
		OperationID: "get-provider-private-cidrs",
		Method:      http.MethodGet,
		Path:        server.AdminProviderPrivateCIDRsPath,
		Tags:        tags,
		Summary:     "Read the private provider allowlist",
		Description: "The non-public networks a provider's base URL may point into: install_cidrs for install providers, organization_cidrs for an organization's. An empty list refuses every non-public address. Needs InstallProviders: Read (global Admin; an install token may hold it, a project token and an organization token are refused).",
		Permission:  installProvidersRead,
	}, a.Get); err != nil {
		return err
	}
	return server.Register(router, server.Operation{
		OperationID: "set-provider-private-cidrs",
		Method:      http.MethodPut,
		Path:        server.AdminProviderPrivateCIDRsPath,
		Tags:        tags,
		Summary:     "Set the private provider allowlist",
		Description: "Replaces both lists; an omitted or empty one clears it. Every entry must be a CIDR (192.168.77.11/32); 0.0.0.0/0 and any range containing loopback, link-local, the cloud metadata addresses, the unspecified address or multicast space is 422, as is more than 64 entries. The API checks a provider URL against it and the egress proxy enforces it. Needs InstallProviders: Patch (global Admin).",
		Permission:  installProvidersPatch,
	}, a.Set)
}
