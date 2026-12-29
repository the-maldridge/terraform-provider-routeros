package routeros

import (
	"context"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// testApiConnections holds the API connections that the acceptance tests open.
//
// Terraform starts the provider as a new process for each command, and its API connection ends with the process. The
// tests run one provider in their own process, and each command opens a new connection. RouterOS counts each open
// connection as a job, and at about 500 jobs /execute fails, for example with "too many parallel jobs".
var testApiConnections struct {
	sync.Mutex
	runningTests int
	clients      []*ApiClient
}

// trackApiConnections makes provider add its API connections to testApiConnections.
func trackApiConnections(provider *schema.Provider) {
	configure := provider.ConfigureContextFunc
	provider.ConfigureContextFunc = func(ctx context.Context, d *schema.ResourceData) (interface{}, diag.Diagnostics) {
		client, diags := configure(ctx, d)
		if api, ok := client.(*ApiClient); ok {
			testApiConnections.Lock()
			defer testApiConnections.Unlock()
			testApiConnections.clients = append(testApiConnections.clients, api)
		}
		return client, diags
	}
}

// closeApiConnectionsAfter closes the connections at the end of the test. Parallel tests use the same provider, so the
// last running test closes them.
func closeApiConnectionsAfter(t *testing.T) {
	testApiConnections.Lock()
	defer testApiConnections.Unlock()
	testApiConnections.runningTests++

	t.Cleanup(func() {
		testApiConnections.Lock()
		defer testApiConnections.Unlock()
		testApiConnections.runningTests--
		if testApiConnections.runningTests > 0 {
			return
		}
		for _, client := range testApiConnections.clients {
			if err := client.Close(); err != nil {
				t.Logf("closing an API connection: %v", err)
			}
		}
		testApiConnections.clients = nil
	})
}
