package routeros

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	sdkterraform "github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

type bridgeDefaultsCase struct {
	desc, resourceType string
	// always is in the configuration of each step. RouterOS returns some settings only if another one is on.
	always   string
	settings map[string]string
}

// bridgeDefaultsCases have a value for each setting that is not its default. The test leaves out the settings that the
// router does not support.
var bridgeDefaultsCases = []bridgeDefaultsCase{
	{
		desc: "bridge", resourceType: testBridge,
		always: `
  vlan_filtering    = true
  igmp_snooping     = true
  multicast_querier = true
  dhcp_snooping     = true
  protocol_mode     = "mstp"`,
		settings: map[string]string{
			"add_dhcp_option82": "true", "ageing_time": "7m", "arp": "reply-only", "arp_inspection": "true", "arp_timeout": "45s",
			"dhcp_agent_circuit_id": `a "b" $c \d`, "dhcp_agent_remote_id": "remote", "dhcpv6_agent_circuit_id": "circuit",
			"dhcpv6_agent_remote_id": "remote", "dhcpv6_snooping": "true", "disabled": "true", "ether_type": "0x88a8", "fast_forward": "false",
			"forward_delay": "10s", "frame_types": "admit-only-vlan-tagged", "igmp_version": "3", "ingress_filtering": "false",
			"ip_source_guard": "true", "last_member_interval": "2s", "last_member_query_count": "3", "max_hops": "10",
			"max_learned_entries": "100", "max_message_age": "15s", "membership_interval": "5m", "mlag_heartbeat": "3s",
			"mlag_init_delay": "2m", "mlag_lacp_fallback": "false", "mlag_peer_port": "ether3", "mlag_priority": "10", "mld_version": "2",
			"mtu": "1400", "multicast_router": "permanent", "mvrp": "true", "port_cost_mode": "short", "priority": "0x1000", "pvid": "20",
			"querier_interval": "4m", "querier_uses_bridge_address": "false", "query_interval": "2m", "query_response_interval": "9s",
			"ra_guard": "true", "region_name": "region", "region_revision": "2", "startup_query_count": "3",
			"startup_query_interval": "30s", "transmit_hold_count": "5",
		},
	},
	{
		// The settings that the first case always has, and the settings that it cannot have.
		desc: "features of a bridge", resourceType: testBridge,
		settings: map[string]string{
			"dhcp_snooping": "true", "forward_reserved_addresses": "true", "igmp_snooping": "true", "protocol_mode": "none",
			"vlan_filtering": "true",
		},
	},
	{
		// RouterOS returns multicast_querier only if igmp_snooping is on.
		desc: "querier", resourceType: testBridge, always: "  igmp_snooping = true", settings: map[string]string{"multicast_querier": "true"},
	},
	{
		desc: "port", resourceType: testBridgePort,
		settings: map[string]string{
			"auto_isolate": "true", "bpdu_guard": "true", "broadcast_flood": "false", "edge": "yes", "fast_leave": "true",
			"frame_types": "admit-only-vlan-tagged", "horizon": "5", "hw": "false", "ingress_filtering": "false", "internal_path_cost": "99",
			"learn": "no", "multicast_router": "permanent", "mvrp_applicant_state": "non-participant", "mvrp_registrar_state": "fixed",
			"path_cost": "99", "point_to_point": "yes", "priority": "0x50", "pvid": "20", "restricted_role": "true", "restricted_tcn": "true",
			"tag_stacking": "true", "trusted": "true", "trusted_arp": "true", "trusted_dhcpv6": "true", "trusted_ra": "true",
			"unknown_multicast_flood": "false", "unknown_unicast_flood": "false",
		},
	},
	{
		// RouterOS does not return hw of a disabled port.
		desc: "disabled port", resourceType: testBridgePort, settings: map[string]string{"disabled": "true", "pvid": "20"},
	},
}

// Each optional setting must be in bridgeDefaultsCases.
func TestBridgeDefaultsCasesHaveEachSetting(t *testing.T) {
	notTested := []string{KeyComment, "admin_mac", "auto_mac"} // See TestAccInterfaceBridgeMac.
	for resourceType := range resourcesWithVersionDefaults {
		for name, attribute := range Provider().ResourcesMap[resourceType].Schema {
			if reMetadataFields.MatchString(name) || !attribute.Optional || slices.Contains(notTested, name) {
				continue
			}
			tested := slices.ContainsFunc(bridgeDefaultsCases, func(tc bridgeDefaultsCase) bool {
				_, ok := tc.settings[name]
				return ok && tc.resourceType == resourceType
			})
			if !tested {
				t.Errorf("%s.%s is not in bridgeDefaultsCases", resourceType, name)
			}
		}
	}
}

// A setting of a bridge or of a bridge port goes back to the default of RouterOS when it is not in the configuration.
// The first step compares the defaults of the provider with the item that RouterOS creates.
func TestAccInterfaceBridgeDefaults(t *testing.T) {
	if os.Getenv(resource.EnvTfAcc) == "" {
		t.Skipf("Acceptance tests skipped unless env '%s' set", resource.EnvTfAcc)
	}
	config := func(resourceType, body string) string {
		if resourceType == testBridge {
			return fmt.Sprintf("%s\nresource \"routeros_interface_bridge\" \"test\" {\n  name = \"defaults\"\n%s\n}\n", providerConfig, body)
		}
		return fmt.Sprintf(`%s
resource "routeros_interface_bridge" "bridge" {
  name           = "defaults"
  vlan_filtering = true
}
resource "routeros_interface_bridge_port" "test" {
  bridge    = routeros_interface_bridge.bridge.name
  interface = "ether3"
%s
}
`, providerConfig, body)
	}

	for _, tc := range bridgeDefaultsCases {
		for _, transport := range testNames {
			t.Run(tc.desc+"/"+transport, func(t *testing.T) {
				testAccPreCheck(t)
				testSetTransportEnv(t, transport)
				raw := sdkterraform.NewResourceConfigRaw(map[string]interface{}{"insecure": true})
				if diags := testAccProvider.Configure(context.Background(), raw); diags.HasError() {
					t.Fatalf("provider configuration: %v", diags)
				}
				s := testAccProvider.ResourcesMap[tc.resourceType].Schema
				path := GetMetadata(s).Path
				settings := MikrotikItem{} // The RouterOS names and values.
				lines := []string{tc.always}
				for name, value := range tc.settings {
					if testRouterSupports(t, s, name) {
						settings[testParameter(s, name)] = BoolToMikrotikJSONStr(value)
						lines = append(lines, fmt.Sprintf("  %s = %q", name, value))
					}
				}
				sort.Strings(lines)

				address := tc.resourceType + ".test"
				var id string
				var fresh MikrotikItem
				read := func() (MikrotikItem, error) {
					rows, err := ReadItems(&ItemId{Id, id}, path, testAccProvider.Meta().(Client))
					if err != nil || len(*rows) != 1 {
						return nil, fmt.Errorf("cannot read %s in %s: %v", id, path, err)
					}
					return (*rows)[0], nil
				}
				isSet := func(*terraform.State) error {
					row, err := read()
					for parameter := range settings {
						if row[parameter] == fresh[parameter] {
							err = errors.Join(err, fmt.Errorf("%s has the default %q", parameter, row[parameter]))
						}
					}
					return err
				}
				isDefault := func(*terraform.State) error {
					row, err := read()
					for parameter := range settings {
						if row[parameter] != fresh[parameter] {
							err = errors.Join(err, fmt.Errorf("%s is %q, and not the default %q", parameter, row[parameter], fresh[parameter]))
						}
					}
					return err
				}
				// The state has the defaults directly after the apply, and not only after the next read.
				stateIsDefault := func(state *terraform.State) (err error) {
					for name := range tc.settings {
						want, returned := fresh[testParameter(s, name)]
						if got := state.RootModule().Resources[address].Primary.Attributes[name]; returned && got != want {
							err = errors.Join(err, fmt.Errorf("the state has %s=%q, want %q", name, got, want))
						}
					}
					return err
				}
				changeByHand := func() {
					if _, err := UpdateItem(&ItemId{Id, id}, path, settings, testAccProvider.Meta().(Client)); err != nil {
						t.Fatal(err)
					}
				}
				update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate)}}
				without := config(tc.resourceType, tc.always)

				resource.Test(t, resource.TestCase{
					PreCheck: func() {
						testAccPreCheck(t)
						testSetTransportEnv(t, transport)
					},
					ProviderFactories: testAccProviderFactories,
					CheckDestroy:      testCheckResourceDestroy(path, tc.resourceType),
					Steps: []resource.TestStep{
						{Config: without, Check: func(state *terraform.State) (err error) {
							id = state.RootModule().Resources[address].Primary.ID
							if fresh, err = read(); err != nil {
								return err
							}
							return testCompareDefaults(t, resourcesWithVersionDefaults[tc.resourceType], s, fresh, tc.always)
						}},
						{Config: config(tc.resourceType, strings.Join(lines, "\n")), Check: isSet},
						// The settings are removed from the configuration.
						{Config: without, ConfigPlanChecks: update, Check: resource.ComposeAggregateTestCheckFunc(isDefault, stateIsDefault)},
						// Somebody changes the settings on the router, and the configuration does not have them.
						{PreConfig: changeByHand, Config: without, ConfigPlanChecks: update, Check: isDefault},
					},
				})
			})
		}
	}
}

// testCompareDefaults compares the defaults of the provider with a new item. The provider must have a default for each
// setting that the router supports, and for no other setting.
func testCompareDefaults(t *testing.T, v versionDefaults, s map[string]*schema.Schema, fresh MikrotikItem, configured string) error {
	defaults, err := v.current()
	if err != nil {
		return err
	}
	for name, attribute := range s {
		if !attribute.Optional || !attribute.Computed || reMetadataFields.MatchString(name) || name == "admin_mac" {
			continue
		}
		want, ok := defaults[name]
		if supported := testRouterSupports(t, s, name); supported != ok {
			err = errors.Join(err, fmt.Errorf("RouterOS %s supports %s: %t, the provider has a default: %t", RouterOSVersion, name, supported, ok))
		}
		got, returned := fresh[testParameter(s, name)]
		if slices.Contains(strings.Fields(configured), name) || !returned {
			continue
		}
		if ok && got != fmt.Sprint(want) {
			err = errors.Join(err, fmt.Errorf("the default of %s in RouterOS %s is %q, and the provider has %q", name, RouterOSVersion, got, fmt.Sprint(want)))
		}
	}
	return err
}

func testRouterSupports(t *testing.T, s map[string]*schema.Schema, name string) bool {
	t.Helper()
	supported, err := routerSupports(GetMetadata(s).Path, testParameter(s, name), testAccProvider.Meta().(Client))
	if err != nil {
		t.Fatal(err)
	}
	return supported
}

// testParameter returns the RouterOS name of an attribute, which can depend on the version.
func testParameter(s map[string]*schema.Schema, name string) string {
	if renamed, ok := driftAttributeSlice.GetDriftMap(RouterOSVersion, GetMetadata(s).Path, false)[name]; ok {
		return SnakeToKebab(renamed)
	}
	return SnakeToKebab(name)
}
