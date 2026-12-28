package routeros

import (
	"context"
	"fmt"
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

// RouterOS returns a queue field of a profile only when it is set, so its removal must show in the plan.
func TestIpHotspotUserProfileUnsetsARemovedQueueField(t *testing.T) {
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

func TestAccIpHotspotUserProfileTest_queue(t *testing.T) {
	const path = "/ip/hotspot/user/profile"
	config := func(queue string) string {
		return providerConfig + fmt.Sprintf(`
resource "routeros_ip_hotspot_user_profile" "test" {
  name           = "queue-profile"
  add_mac_cookie = true
  %s
}
`, queue)
	}
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			var profile MikrotikItem
			setQueue := func() {
				id := &ItemId{Id, profile.GetID(Id)}
				if _, err := UpdateItem(id, path, MikrotikItem{"parent-queue": "none"}, testAccProvider.Meta().(Client)); err != nil {
					t.Fatal(err)
				}
			}
			noQueue := func(*tfstate.State) error {
				rows, err := ReadItems(&ItemId{Id, profile.GetID(Id)}, path, testAccProvider.Meta().(Client))
				if err != nil {
					return err
				}
				if len(*rows) != 1 || (*rows)[0]["parent-queue"] != "" || (*rows)[0]["queue-type"] != "" {
					return fmt.Errorf("the router holds %v, want one profile without queue fields", *rows)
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
					{
						Config: config("parent_queue = \"none\"\n  queue_type   = \"hotspot-default\""),
						Check:  testCheckResourceExists(testIpHotspotUserProfile, path, &profile),
					},
					{Config: config(""), ConfigPlanChecks: update, Check: noQueue},
					{PreConfig: setQueue, Config: config(""), ConfigPlanChecks: update, Check: noQueue},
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
