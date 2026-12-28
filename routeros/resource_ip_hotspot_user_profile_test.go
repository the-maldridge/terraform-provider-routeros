package routeros

import (
	"context"
	"fmt"
	"maps"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	tfstate "github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testIpHotspotUserProfile = "routeros_ip_hotspot_user_profile.test"

func TestAccIpHotspotUserProfileTest_basic(t *testing.T) {
	// t.Parallel()
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckResourceDestroy("/ip/hotspot/user/profile", "routeros_ip_hotspot_user_profile"),
				Steps: []resource.TestStep{
					{
						Config: testAccIpHotspotUserProfileConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpHotspotUserProfile),
							resource.TestCheckResourceAttr(testIpHotspotUserProfile, "advertise", "true"),
						),
					},
				},
			})

		})
	}
}

// RouterOS returns these fields of a profile only when they are set, so their removal must show in the plan.
func TestIpHotspotUserProfileUnsetsARemovedField(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	r := ResourceIpHotspotUserProfile()
	for field := range loadSkipFields(r.Schema[MetaSetUnsetFields].Default.(string)) {
		t.Run(field, func(t *testing.T) {
			config := rawConfigFor(r, map[string]cty.Value{"name": cty.StringVal("p")})
			state := &terraform.InstanceState{ID: "*1", Attributes: map[string]string{"name": "p", field: "none"}, RawConfig: config}

			diff, err := r.Diff(context.Background(), state, terraform.NewResourceConfigShimmed(config, r.CoreConfigSchema()), nil)
			if err != nil {
				t.Fatal(err)
			}
			if diff == nil || diff.Attributes[field] == nil {
				t.Fatalf("the plan does not show that %v was removed", field)
			}
			diff.RawConfig = config
			d, err := schema.InternalMap(r.Schema).Data(state, diff)
			if err != nil {
				t.Fatal(err)
			}
			item, _ := TerraformResourceDataToMikrotik(r.Schema, d)
			if _, ok := item["!"+SnakeToKebab(field)]; !ok {
				t.Errorf("the request does not unset %v: %v", field, item)
			}
		})
	}
}

// The removal of one of these fields sets the default of RouterOS.
func TestIpHotspotUserProfileRemovedFieldGetsTheDefault(t *testing.T) {
	r := ResourceIpHotspotUserProfile()
	config := rawConfigFor(r, map[string]cty.Value{"name": cty.StringVal("p")})
	for field, tc := range map[string]struct{ old, standard string }{
		"add_mac_cookie":     {"false", "true"},
		"address_pool":       {"dhcp", "none"},
		"idle_timeout":       {"10m", "none"},
		"keepalive_timeout":  {"5m", "2m"},
		"mac_cookie_timeout": {"1d", "3d"},
		"session_timeout":    {"1h", "0s"},
		"shared_users":       {"unlimited", "1"},
		"status_autorefresh": {"5m", "1m"},
		"transparent_proxy":  {"true", "false"},
	} {
		for _, value := range []string{tc.old, tc.standard} {
			state := &terraform.InstanceState{ID: "*1", Attributes: map[string]string{"name": "p", field: value}, RawConfig: config}
			diff, err := r.Diff(context.Background(), state, terraform.NewResourceConfigShimmed(config, r.CoreConfigSchema()), nil)
			if err != nil {
				t.Fatal(err)
			}
			planned := value
			if diff != nil && diff.Attributes[field] != nil {
				planned = diff.Attributes[field].New
			}
			if planned != tc.standard {
				t.Errorf("the router holds %v = %q, and the plan gives %q, want %q", field, value, planned, tc.standard)
			}
		}
	}
}

// hotspotProfileTestClient records the profile that the provider sends, and answers with it.
type hotspotProfileTestClient struct{ sent MikrotikItem }

func (c *hotspotProfileTestClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }

func (c *hotspotProfileTestClient) GetTransport() TransportType { return TransportREST }

func (c *hotspotProfileTestClient) SendRequest(method crudMethod, _ *URL, item MikrotikItem, result interface{}) error {
	row := MikrotikItem{".id": "*1", "name": "p"}
	if method == crudRead {
		*result.(*[]MikrotikItem) = []MikrotikItem{row}
		return nil
	}
	c.sent = item
	*result.(*MikrotikItem) = row
	return nil
}

// RouterOS turns add-mac-cookie on when a request holds mac-cookie-timeout.
func TestIpHotspotUserProfileSendsNoTimeoutOfACookieThatIsOff(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	r := ResourceIpHotspotUserProfile()
	for _, cookie := range []bool{true, false} {
		config := rawConfigFor(r, map[string]cty.Value{"name": cty.StringVal("p"), "add_mac_cookie": cty.BoolVal(cookie)})
		state := &terraform.InstanceState{RawConfig: config}
		diff, err := r.Diff(context.Background(), state, terraform.NewResourceConfigShimmed(config, r.CoreConfigSchema()), nil)
		if err != nil {
			t.Fatal(err)
		}
		diff.RawConfig = config
		for name, run := range map[string]schema.CreateContextFunc{
			"create": r.CreateContext, "update": schema.CreateContextFunc(r.UpdateContext),
		} {
			d, err := schema.InternalMap(r.Schema).Data(state, diff)
			if err != nil {
				t.Fatal(err)
			}
			d.SetId("*1")
			client := &hotspotProfileTestClient{}
			if diags := run(context.Background(), d, client); diags.HasError() {
				t.Fatal(diags)
			}
			if _, ok := client.sent["mac-cookie-timeout"]; ok != cookie {
				t.Errorf("%v with add_mac_cookie = %v sends %v", name, cookie, client.sent)
			}
		}
	}
}

// A profile that sets only its name is equal to a new profile, also after other fields were set and removed.
func TestAccIpHotspotUserProfileTest_removedFields(t *testing.T) {
	const path = "/ip/hotspot/user/profile"
	config := func(fields string) string {
		return providerConfig + fmt.Sprintf(`
resource "routeros_ip_hotspot_user_profile" "test" {
  name = "removed-fields"
  %s
}

resource "routeros_ip_hotspot_user_profile" "cookie_off" {
  name           = "cookie-off"
  add_mac_cookie = false
}
`, fields)
	}
	const fields = `
  address_list         = "list"
  address_pool         = "dhcp"
  idle_timeout         = "10m"
  incoming_filter      = "in"
  incoming_packet_mark = "in-mark"
  insert_queue_before  = "first"
  keepalive_timeout    = "300s"
  mac_cookie_timeout   = "1d"
  on_login             = "login"
  on_logout            = "logout"
  outgoing_filter      = "out"
  outgoing_packet_mark = "out-mark"
  parent_queue         = "none"
  queue_type           = "hotspot-default"
  rate_limit           = "1M/1M"
  session_timeout      = "60m"
  shared_users         = "3"
  status_autorefresh   = "5m"
  transparent_proxy    = true`
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			var newProfile MikrotikItem
			changeByHand := func() {
				_, err := UpdateItem(&ItemId{Id, newProfile.GetID(Id)}, path, MikrotikItem{
					"address-pool": "dhcp", "idle-timeout": "10m", "keepalive-timeout": "5m", "mac-cookie-timeout": "1d",
					"parent-queue": "none", "session-timeout": "1h", "shared-users": "3", "status-autorefresh": "5m",
					"transparent-proxy": "yes",
				}, testAccProvider.Meta().(Client))
				if err != nil {
					t.Fatal(err)
				}
			}
			equalsNewProfile := func(*tfstate.State) error {
				rows, err := ReadItems(&ItemId{Id, newProfile.GetID(Id)}, path, testAccProvider.Meta().(Client))
				if err != nil {
					return err
				}
				if len(*rows) != 1 || !maps.Equal((*rows)[0], newProfile) {
					return fmt.Errorf("the router holds %v, want %v", *rows, newProfile)
				}
				return nil
			}
			update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(testIpHotspotUserProfile, plancheck.ResourceActionUpdate),
			}}
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckResourceDestroy(path, "routeros_ip_hotspot_user_profile"),
				Steps: []resource.TestStep{
					{Config: config(""), Check: testCheckResourceExists(testIpHotspotUserProfile, path, &newProfile)},
					{Config: config(fields)},
					{Config: config(""), ConfigPlanChecks: update, Check: equalsNewProfile},
					{PreConfig: changeByHand, Config: config(""), ConfigPlanChecks: update, Check: equalsNewProfile},
					{Config: config("add_mac_cookie = false"), ConfigPlanChecks: update},
					{Config: config(""), ConfigPlanChecks: update, Check: equalsNewProfile},
				},
			})
		})
	}
}

func testAccIpHotspotUserProfileConfig() string {
	return fmt.Sprintf(`%v

resource "routeros_ip_hotspot_user_profile" "test" {
  add_mac_cookie     = true
  address_list       = "list-1"
  idle_timeout       = "none"
  keepalive_timeout  = "2m"
  mac_cookie_timeout = "3d"
  name               = "new-profile"
  shared_users       = 3
  status_autorefresh = "2m"
  transparent_proxy  = true
  advertise          = true
}
`, providerConfig)
}
