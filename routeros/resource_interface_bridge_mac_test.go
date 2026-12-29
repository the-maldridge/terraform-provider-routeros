package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestPlanOfBridgeMac(t *testing.T) {
	setTestRouterOSVersion(t, "7.24.8")
	null, unknown := cty.NullVal(cty.DynamicPseudoType), cty.UnknownVal(cty.String)
	onRouter, other := cty.StringVal("02:00:00:00:00:01"), cty.StringVal("02:00:00:00:00:02")

	for _, tc := range []struct {
		desc                                string
		wasConfigured                       cty.Value
		configAdmin, configAuto             cty.Value
		wantAdmin, wantAuto, wantConfigured cty.Value
	}{
		{"never configured", cty.False, null, null, onRouter, cty.False, cty.False},
		{"never configured, state of an older release", null, null, null, onRouter, cty.False, null},
		{"configured", cty.True, onRouter, cty.False, onRouter, cty.False, cty.True},
		{"configured, state of an older release", null, onRouter, cty.False, onRouter, cty.False, cty.True},
		{"changed", cty.True, other, cty.False, other, cty.False, cty.True},
		{"removed", cty.True, null, null, unknown, cty.True, cty.False},
		// Without auto_mac = false, RouterOS does not use admin_mac.
		{"only auto_mac removed", cty.True, onRouter, null, onRouter, cty.False, cty.True},
		{"only admin_mac removed", cty.True, null, cty.False, onRouter, cty.False, cty.True},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			state := map[string]cty.Value{"id": cty.StringVal("*1"), "name": cty.StringVal("b"), "admin_mac": onRouter, "auto_mac": cty.False}
			config := map[string]cty.Value{"name": cty.StringVal("b")}
			for name, value := range map[string]cty.Value{"admin_mac": tc.configAdmin, "auto_mac": tc.configAuto} {
				if !value.IsNull() {
					config[name] = value
				}
			}
			if !tc.wasConfigured.IsNull() {
				state["mac_configured"] = tc.wasConfigured
			}
			for name, want := range map[string]cty.Value{"admin_mac": tc.wantAdmin, "auto_mac": tc.wantAuto, "mac_configured": tc.wantConfigured} {
				got, err := planAttribute(t, &defaultsTestClient{}, "routeros_interface_bridge", name, state, config)
				if err != "" {
					t.Fatal(err)
				}
				if want.RawEquals(null) {
					want = cty.NullVal(attributeType(t, "routeros_interface_bridge", name))
				}
				if !got.RawEquals(want) {
					t.Errorf("the plan sets %s to %#v, want %#v", name, got, want)
				}
			}
		})
	}
}

// The bridge keeps a MAC address that Terraform did not set. If the configuration sets one and then removes it, RouterOS
// selects the MAC address again.
func TestAccInterfaceBridgeMac(t *testing.T) {
	const address, path = "routeros_interface_bridge.mac", "/interface/bridge"
	const factory, own = "02:00:00:00:00:01", "02:00:00:00:00:02"
	config := func(body string) string {
		return fmt.Sprintf("%s\nresource \"routeros_interface_bridge\" \"mac\" {\n  name = \"mac\"\n  %s\n}\n", providerConfig, body)
	}

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			var id string
			routerHas := func(adminMac, autoMac string) resource.TestCheckFunc {
				return func(state *terraform.State) error {
					id = state.RootModule().Resources[address].Primary.ID
					rows, err := ReadItems(&ItemId{Id, id}, path, testAccProvider.Meta().(Client))
					if err != nil || len(*rows) != 1 {
						return fmt.Errorf("cannot read the bridge %s: %v", id, err)
					}
					if row := (*rows)[0]; row["admin-mac"] != adminMac || row["auto-mac"] != autoMac {
						return fmt.Errorf("the router has admin-mac=%s auto-mac=%s, want %s and %s", row["admin-mac"], row["auto-mac"], adminMac, autoMac)
					}
					return nil
				}
			}
			setFactoryMac := func() {
				item := MikrotikItem{"admin-mac": factory, "auto-mac": "no"}
				if _, err := UpdateItem(&ItemId{Id, id}, path, item, testAccProvider.Meta().(Client)); err != nil {
					t.Fatal(err)
				}
			}
			plan := func(check plancheck.PlanCheck) resource.ConfigPlanChecks {
				return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{check}}
			}
			noChange := plan(plancheck.ExpectEmptyPlan())
			update := plan(plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate))

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckResourceDestroy(path, "routeros_interface_bridge"),
				Steps: []resource.TestStep{
					{Config: config(""), Check: routerHas("", "true")},
					{PreConfig: setFactoryMac, Config: config(""), ConfigPlanChecks: noChange, Check: routerHas(factory, "false")},
					// The change of a different setting.
					{Config: config(`ageing_time = "7m"`), ConfigPlanChecks: update, Check: resource.ComposeTestCheckFunc(
						routerHas(factory, "false"), resource.TestCheckResourceAttr(address, "admin_mac", factory))},
					{Config: config("admin_mac = \"" + own + "\"\n  auto_mac = false"), ConfigPlanChecks: update, Check: routerHas(own, "false")},
					{Config: config(""), ConfigPlanChecks: update, Check: routerHas("", "true")},
					{PreConfig: setFactoryMac, Config: config(""), ConfigPlanChecks: noChange, Check: routerHas(factory, "false")},
					// Only one of the two settings.
					{Config: config("admin_mac = \"" + own + "\""), ConfigPlanChecks: update, Check: routerHas(own, "false")},
					{Config: config(""), ConfigPlanChecks: update, Check: routerHas("", "true")},
				},
			})
		})
	}
}
