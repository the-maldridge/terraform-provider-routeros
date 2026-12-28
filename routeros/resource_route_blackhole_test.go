package routeros

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

var blackholeRoutes = map[string]struct{ path, dst, otherDst, gateway string }{
	"routeros_ip_route":   {"/ip/route", "192.0.2.0/24", "198.51.100.0/24", "192.168.103.1"},
	"routeros_ipv6_route": {"/ipv6/route", "2001:db8:fe::/48", "2001:db8:ff::/48", "2001:db8:1000::1"},
}

func TestRouteNeedsGatewayOrBlackhole(t *testing.T) {
	for name, route := range blackholeRoutes {
		for _, tc := range []struct {
			desc    string
			config  map[string]cty.Value
			wantErr bool
		}{
			{"gateway", map[string]cty.Value{"gateway": cty.StringVal("ether1")}, false},
			{"gateway, blackhole = false", map[string]cty.Value{"gateway": cty.StringVal("ether1"), "blackhole": cty.False}, false},
			{"gateway is not known yet", map[string]cty.Value{"gateway": cty.UnknownVal(cty.String)}, false},
			{"blackhole = true", map[string]cty.Value{"blackhole": cty.True}, false},
			{"blackhole is not known yet", map[string]cty.Value{"blackhole": cty.UnknownVal(cty.Bool)}, false},
			{"blackhole = false", map[string]cty.Value{"blackhole": cty.False}, true},
			{"none", map[string]cty.Value{}, true},
		} {
			t.Run(name+"/"+tc.desc, func(t *testing.T) {
				tc.config["dst_address"] = cty.StringVal(route.dst)
				_, err := routeData(Provider().ResourcesMap[name], &terraform.InstanceState{}, tc.config)
				if (err != nil) != tc.wantErr {
					t.Errorf("error = %v, want an error: %v", err, tc.wantErr)
				}
			})
		}
	}
}

// routeData plans config on top of state, and returns the data that the apply gets.
func routeData(r *schema.Resource, state *terraform.InstanceState, config map[string]cty.Value) (*schema.ResourceData, error) {
	raw := rawConfigFor(r, config)
	state.RawConfig = raw
	diff, err := r.Diff(context.Background(), state, terraform.NewResourceConfigShimmed(raw, r.CoreConfigSchema()), nil)
	if err != nil {
		return nil, err
	}
	diff.RawConfig = raw
	return schema.InternalMap(r.Schema).Data(state, diff)
}

// RouterOS makes a route a blackhole route when the request holds blackhole, whatever its value.
func TestRouteSendsBlackhole(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	const gateway, blackhole = "ether1", "true"
	for name, route := range blackholeRoutes {
		for _, tc := range []struct {
			desc   string
			state  map[string]string
			config map[string]cty.Value
			want   string
		}{
			{"create, true", nil, map[string]cty.Value{"blackhole": cty.True}, "blackhole"},
			{"create, false", nil, map[string]cty.Value{"gateway": cty.StringVal(gateway), "blackhole": cty.False}, "!blackhole"},
			{"create, not set", nil, map[string]cty.Value{"gateway": cty.StringVal(gateway)}, ""},
			{"update to true", map[string]string{"gateway": gateway}, map[string]cty.Value{"blackhole": cty.True}, "blackhole"},
			{"update to false", map[string]string{"blackhole": blackhole},
				map[string]cty.Value{"gateway": cty.StringVal(gateway), "blackhole": cty.False}, "!blackhole"},
			{"update, removed", map[string]string{"blackhole": blackhole}, map[string]cty.Value{"gateway": cty.StringVal(gateway)}, "!blackhole"},
			{"update of another field", map[string]string{"blackhole": blackhole},
				map[string]cty.Value{"blackhole": cty.True, KeyComment: cty.StringVal("new")}, "blackhole"},
		} {
			t.Run(name+"/"+tc.desc, func(t *testing.T) {
				r := Provider().ResourcesMap[name]
				tc.config["dst_address"] = cty.StringVal(route.dst)
				state := &terraform.InstanceState{}
				if tc.state != nil {
					tc.state["dst_address"] = route.dst
					state.ID, state.Attributes = "*1", tc.state
				}
				d, err := routeData(r, state, tc.config)
				if err != nil {
					t.Fatal(err)
				}
				if tc.state == nil {
					d.MarkNewResource()
				}

				item, _ := TerraformResourceDataToMikrotik(r.Schema, d)

				var got string
				for _, field := range []string{"blackhole", "!blackhole"} {
					if _, ok := item[field]; ok {
						got += field
					}
				}
				if got != tc.want {
					t.Errorf("the request holds %q, want %q: %v", got, tc.want, item)
				}
			})
		}
	}
}

// RouterOS returns blackhole with an empty value for a blackhole route, and leaves it out for every other route.
func TestRouteReadsBlackhole(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	for name, route := range blackholeRoutes {
		for want, item := range map[bool]MikrotikItem{
			true:  {".id": "*1", "dst-address": route.dst, "blackhole": ""},
			false: {".id": "*1", "dst-address": route.dst, "gateway": route.gateway},
		} {
			t.Run(fmt.Sprintf("%s/%v", name, want), func(t *testing.T) {
				r := Provider().ResourcesMap[name]
				d := r.TestResourceData()
				if diags := MikrotikResourceDataToTerraform(item, r.Schema, d); diags.HasError() {
					t.Fatal(diags)
				}
				if got := d.Get("blackhole"); got != want {
					t.Errorf("blackhole = %v, want %v", got, want)
				}
			})
		}
	}
}

func TestAccRouteTest_blackhole(t *testing.T) {
	for name, route := range blackholeRoutes {
		config := func(arguments string) string {
			return providerConfig + fmt.Sprintf(`
resource %[1]q "route" {
	dst_address = %[2]q
	%[3]s
}

resource %[1]q "not_blackhole" {
	dst_address = %[4]q
	gateway     = %[5]q
	blackhole   = false
}
`, name, route.dst, arguments, route.otherDst, route.gateway)
		}
		blackhole := resource.TestStep{
			Config: config("blackhole = true"),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(name+".route", "blackhole", "true"),
				resource.TestCheckResourceAttr(name+".not_blackhole", "blackhole", "false"),
			),
		}
		gateway := func(arguments string) resource.TestStep {
			return resource.TestStep{
				Config: config(fmt.Sprintf("gateway = %q\n%s", route.gateway, arguments)),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(name+".route", "blackhole", "false"),
					resource.TestCheckResourceAttr(name+".route", "gateway", route.gateway),
				),
			}
		}

		for _, transport := range testNames {
			t.Run(name+"/"+transport, func(t *testing.T) {
				resource.Test(t, resource.TestCase{
					PreCheck: func() {
						testAccPreCheck(t)
						testSetTransportEnv(t, transport)
					},
					ProviderFactories: testAccProviderFactories,
					CheckDestroy:      testCheckResourceDestroy(route.path, name),
					Steps:             []resource.TestStep{blackhole, gateway(""), blackhole, gateway("blackhole = false")},
				})
			})
		}
	}
}
