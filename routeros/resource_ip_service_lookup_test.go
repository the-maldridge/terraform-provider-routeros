package routeros

import (
	"context"
	"errors"
	"path"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// ipServiceTestClient answers a read with the rows that match the query, as RouterOS does, and records each update.
type ipServiceTestClient struct {
	rows      []MikrotikItem
	updates   map[string]MikrotikItem
	updateErr error
}

func (c *ipServiceTestClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }

func (c *ipServiceTestClient) GetTransport() TransportType { return TransportREST }

func (c *ipServiceTestClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	switch method {
	case crudRead:
		key, value, _ := strings.Cut(strings.TrimPrefix(url.Query[0], "?"), "=")
		for _, row := range c.rows {
			if row[key] == value {
				*result.(*[]MikrotikItem) = append(*result.(*[]MikrotikItem), row)
			}
		}
	case crudUpdate:
		if c.updateErr != nil {
			return c.updateErr
		}
		c.updates[path.Base(url.Path)] = item
	}
	return nil
}

// The dynamic row of a connection comes first, so a lookup that takes the first row gets the wrong one.
func newIpServiceTestClient() *ipServiceTestClient {
	return &ipServiceTestClient{updates: map[string]MikrotikItem{}, rows: []MikrotikItem{
		{".id": "*A", "name": "ssh", "port": "22", "dynamic": "true", "connection": "true"},
		{".id": "*1", "name": "ssh", "port": "22", "dynamic": "false"},
		// RouterOS before 7.19 has no dynamic property.
		{".id": "*2", "name": "telnet", "port": "23"},
		{".id": "*E", "name": "dhcpclient", "port": "68", "dynamic": "true"},
		{".id": "*3", "name": "www", "port": "80", "dynamic": "false"},
		{".id": "*4", "name": "www", "port": "81", "dynamic": "false"},
	}}
}

func ipServiceData(t *testing.T, r *schema.Resource, id, numbers string) *schema.ResourceData {
	t.Helper()
	return r.Data(&terraform.InstanceState{
		ID:         id,
		Attributes: map[string]string{"numbers": numbers, "port": "2222"},
		RawConfig:  rawConfigFor(r, map[string]cty.Value{"numbers": cty.StringVal(numbers), "port": cty.NumberIntVal(2222)}),
	})
}

func TestIpServiceCreateUpdatesTheConfiguredRow(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	r := ResourceIpService()
	for numbers, wantId := range map[string]string{"ssh": "*1", "telnet": "*2"} {
		t.Run(numbers, func(t *testing.T) {
			client, d := newIpServiceTestClient(), ipServiceData(t, r, "", numbers)

			if diags := r.CreateContext(context.Background(), d, client); diags.HasError() {
				t.Fatal(diags)
			}
			if d.Id() != wantId || d.Get("numbers") != numbers {
				t.Errorf("id = %q and numbers = %q, want %q and %q", d.Id(), d.Get("numbers"), wantId, numbers)
			}
			item, ok := client.updates[wantId]
			if !ok || len(client.updates) != 1 || item["port"] != "2222" {
				t.Errorf("updates = %v, want one of %v with port 2222", client.updates, wantId)
			}
			if _, ok := item["numbers"]; ok {
				t.Errorf("the update of a row by its .id holds numbers: %v", item)
			}
		})
	}
}

// Terraform saves a resource that has an id, also when its create fails.
func TestIpServiceFailedCreateLeavesNoId(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	r := ResourceIpService()
	for desc, tc := range map[string]struct {
		numbers string
		err     error
	}{
		"unknown name":        {numbers: "api"},
		"two configured rows": {numbers: "www"},
		"refused update":      {numbers: "ssh", err: errors.New("refused")},
	} {
		t.Run(desc, func(t *testing.T) {
			client, d := newIpServiceTestClient(), ipServiceData(t, r, "", tc.numbers)
			client.updateErr = tc.err

			if diags := r.CreateContext(context.Background(), d, client); !diags.HasError() {
				t.Error("the create gave no error")
			}
			if d.Id() != "" || len(client.updates) != 0 {
				t.Errorf("id = %q and updates = %v, want none", d.Id(), client.updates)
			}
		})
	}
}

func TestIpServiceImport(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	r := ResourceIpService()
	for importId, want := range map[string]struct{ id, numbers string }{
		"ssh":          {"*1", "ssh"},
		"name=ssh":     {"*1", "ssh"},
		"*1":           {"*1", "ssh"},
		"dhcpclient":   {"*E", "dhcpclient"},
		"dynamic=true": {}, // The filter for dynamic rows is only for a lookup by name.
		"www":          {},
		"unknown":      {},
	} {
		t.Run(importId, func(t *testing.T) {
			client, d := newIpServiceTestClient(), r.TestResourceData()
			d.SetId(importId)

			_, err := r.Importer.StateContext(context.Background(), d, client)
			if want.id == "" {
				if err == nil {
					t.Errorf("the import gave id %q, want an error", d.Id())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if diags := r.ReadContext(context.Background(), d, client); diags.HasError() {
				t.Fatal(diags)
			}
			if d.Id() != want.id || d.Get("numbers") != want.numbers {
				t.Errorf("id = %q and numbers = %q, want %v", d.Id(), d.Get("numbers"), want)
			}
		})
	}
}

// An update goes to the row of the .id, so a different service needs a different resource.
func TestIpServiceNumbersReplacesTheResource(t *testing.T) {
	if !ResourceIpService().Schema["numbers"].ForceNew {
		t.Error("a change of numbers does not replace the resource")
	}
}

func TestIpServiceUpgradesNameToId(t *testing.T) {
	r := ResourceIpService()
	if r.SchemaVersion != 1 || len(r.StateUpgraders) != 1 {
		t.Fatalf("schema version %d with %d upgraders, want 1 and 1", r.SchemaVersion, len(r.StateUpgraders))
	}
	state, err := r.StateUpgraders[0].Upgrade(context.Background(), map[string]interface{}{"id": "ssh", "numbers": "ssh"},
		newIpServiceTestClient())
	if err != nil {
		t.Fatal(err)
	}
	if state["id"] != "*1" {
		t.Errorf("id = %v, want *1", state["id"])
	}
}
