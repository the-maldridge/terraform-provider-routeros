package routeros

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// ipsecKeyTestClient holds one RSA key at most. It accepts requests for one menu only, as a router does.
type ipsecKeyTestClient struct {
	transport TransportType
	menu      string
	key       MikrotikItem
}

func (c *ipsecKeyTestClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }
func (c *ipsecKeyTestClient) GetTransport() TransportType  { return c.transport }
func (c *ipsecKeyTestClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	menu := url.Path
	if c.transport == TransportREST {
		menu = strings.TrimSuffix(strings.TrimSuffix(menu, "/generate-key"), "/*1")
	}
	if menu != c.menu {
		return fmt.Errorf("no such command: %v", url.Path)
	}

	switch method {
	case crudGenerateKey:
		c.key = MikrotikItem{".id": "*1", "name": item["name"], "key-size": item["key-size"], "private-key": "true", "rsa": "true"}
	case crudRead:
		if c.key != nil {
			*result.(*[]MikrotikItem) = []MikrotikItem{c.key}
		}
	case crudUpdate:
		for field := range item {
			if field != "name" && field != ".id" {
				return fmt.Errorf("unknown parameter %v", field)
			}
		}
		c.key["name"] = item["name"]
	case crudDelete:
		c.key = nil
	default:
		return fmt.Errorf("unexpected method %v", method)
	}
	return nil
}

func TestIpIpsecKeyUsesTheMenuOfTheRouterOSVersion(t *testing.T) {
	r := ResourceIpIpsecKey()
	ctx := context.Background()

	for _, tc := range []struct{ version, menu string }{
		{"7.12.2", "/ip/ipsec/key"},
		{"7.19.6", "/ip/ipsec/key"},
		{"7.20", "/ip/ipsec/key/rsa"},
		{"7.20.8", "/ip/ipsec/key/rsa"},
		{"7.25.3", "/ip/ipsec/key/rsa"},
	} {
		for _, transport := range []TransportType{TransportAPI, TransportREST} {
			t.Run(fmt.Sprintf("%v/%v", tc.version, transport), func(t *testing.T) {
				setTestRouterOSVersion(t, tc.version)
				client := &ipsecKeyTestClient{transport: transport, menu: tc.menu}
				keyWithName := func(name string) *schema.ResourceData {
					d := r.TestResourceData()
					d.SetId("*1")
					for field, value := range map[string]interface{}{"name": name, "key_size": 2048} {
						if err := d.Set(field, value); err != nil {
							t.Fatal(err)
						}
					}
					return d
				}

				if diags := r.CreateContext(ctx, keyWithName("key"), client); diags.HasError() {
					t.Fatalf("create: %v", diags)
				}
				if diags := r.UpdateContext(ctx, keyWithName("renamed"), client); diags.HasError() {
					t.Fatalf("update: %v", diags)
				}

				d := r.TestResourceData()
				d.SetId("renamed")
				if _, err := r.Importer.StateContext(ctx, d, client); err != nil {
					t.Fatalf("import: %v", err)
				}
				if diags := r.ReadContext(ctx, d, client); diags.HasError() {
					t.Fatalf("read: %v", diags)
				}
				if d.Id() != "*1" || d.Get("name") != "renamed" || d.Get("key_size") != 2048 {
					t.Errorf("read id=%v name=%v key_size=%v", d.Id(), d.Get("name"), d.Get("key_size"))
				}

				if diags := r.DeleteContext(ctx, d, client); diags.HasError() {
					t.Fatalf("delete: %v", diags)
				}
				if client.key != nil {
					t.Error("the key is still on the router")
				}
			})
		}
	}
}
