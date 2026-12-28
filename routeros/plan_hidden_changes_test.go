package routeros

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	tfstate "github.com/hashicorp/terraform-plugin-testing/terraform"
)

// hiddenLogResources have no default for log, because RouterOS does not return log before somebody sets it. With a
// default, the plan would show a change of each rule in a state that holds no log.
var hiddenLogResources = map[string]string{
	"routeros_interface_bridge_filter": "/interface/bridge/filter",
	"routeros_ip_firewall_filter":      "/ip/firewall/filter",
	"routeros_ip_firewall_nat":         "/ip/firewall/nat",
	"routeros_ip_firewall_raw":         "/ip/firewall/raw",
	"routeros_ipv6_firewall_nat":       "/ipv6/firewall/nat",
}

// planChanges plans an empty configuration on top of a state that holds only attributes, and reports if the plan changes
// field.
func planChanges(t *testing.T, r *schema.Resource, attributes map[string]string, field string) bool {
	t.Helper()
	state := &terraform.InstanceState{ID: "*1", Attributes: attributes, RawConfig: rawConfigFor(r, nil)}
	diff, err := schema.InternalMap(r.Schema).Diff(context.Background(), state, terraform.NewResourceConfigRaw(nil), nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return diff != nil && diff.Attributes[field] != nil
}

// The configuration does not set log, and somebody turns it on. The plan shows it.
func TestPlanShowsLogOfRule(t *testing.T) {
	rules := 0
	for name, r := range Provider().ResourcesMap {
		if s, ok := r.Schema["log"]; !ok || s.Type != schema.TypeBool || r.Schema["chain"] == nil {
			continue
		}
		rules++
		t.Run(name, func(t *testing.T) {
			if !planChanges(t, r, map[string]string{"log": "true"}, "log") {
				t.Error("log is on, and the plan shows no change")
			}
			if planChanges(t, r, map[string]string{"log": "false"}, "log") {
				t.Error("log is off, and the plan shows a change")
			}
			if _, ok := hiddenLogResources[name]; ok && planChanges(t, r, map[string]string{}, "log") {
				t.Error("an old state holds no log, and the plan shows a change")
			}
		})
	}
	if rules == 0 {
		t.Fatal("no resource has log")
	}
}

func TestPlanShowsMdnsRepeatIfaces(t *testing.T) {
	r := Provider().ResourcesMap["routeros_ip_dns"]
	if !planChanges(t, r, map[string]string{"mdns_repeat_ifaces.#": "1", "mdns_repeat_ifaces.0": "bridge"}, "mdns_repeat_ifaces.#") {
		t.Error("the router repeats mDNS on bridge, and the plan shows no change")
	}
	if planChanges(t, r, map[string]string{"mdns_repeat_ifaces.#": "0"}, "mdns_repeat_ifaces.#") {
		t.Error("the router does not repeat mDNS, and the plan shows a change")
	}
}

// changedByHand sets field on the router with change, and checks that the plan shows it and that the apply restores want.
// Then it removes field from the configuration.
func changedByHand(t *testing.T, name, path, field, want string, change MikrotikItem, config, without string) {
	address := name + ".test"
	for _, transport := range testNames {
		t.Run(name+"/"+transport, func(t *testing.T) {
			var row MikrotikItem
			update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
			}}
			holds := func(*tfstate.State) error {
				rows, err := ReadItems(&ItemId{Id, row.GetID(Id)}, path, testAccProvider.Meta().(Client))
				if err != nil {
					return err
				}
				if len(*rows) != 1 || (*rows)[0][field] != want {
					return fmt.Errorf("the router holds %v, want %v=%q", *rows, field, want)
				}
				return nil
			}
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, transport)
				},
				ProviderFactories: testAccProviderFactories,
				Steps: []resource.TestStep{
					{Config: without, Check: testCheckResourceExists(address, path, &row)},
					{
						PreConfig: func() {
							if _, err := UpdateItem(&ItemId{Id, row.GetID(Id)}, path, change, testAccProvider.Meta().(Client)); err != nil {
								t.Fatal(err)
							}
						},
						Config: without, ConfigPlanChecks: update, Check: holds,
					},
					{Config: config},
					{Config: without, ConfigPlanChecks: update, Check: holds},
				},
			})
		})
	}
}

func TestAccPlanShowsMdnsRepeatIfaces(t *testing.T) {
	if !testCheckMinVersion(t, "7.16") {
		t.Logf("Test skipped, the minimum required version is %v", "7.16")
		return
	}
	const without = "\nresource \"routeros_ip_dns\" \"test\" {\n}\n"
	for _, transport := range testNames {
		t.Run(transport, func(t *testing.T) {
			setIfaces := func(value string) {
				client, path := testAccProvider.Meta().(Client), "/ip/dns"
				if client.GetTransport() == TransportREST {
					path += "/set"
				}
				if err := client.SendRequest(crudPost, &URL{Path: path}, MikrotikItem{"mdns-repeat-ifaces": value}, nil); err != nil {
					t.Fatal(err)
				}
			}
			update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("routeros_ip_dns.test", plancheck.ResourceActionUpdate),
			}}
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, transport)
				},
				ProviderFactories: testAccProviderFactories,
				Steps: []resource.TestStep{
					{Config: providerConfig + without},
					{PreConfig: func() { setIfaces("bridge") }, Config: providerConfig + without, ConfigPlanChecks: update},
					{Config: providerConfig + "\nresource \"routeros_ip_dns\" \"test\" {\n\tmdns_repeat_ifaces = [\"bridge\"]\n}\n"},
					{Config: providerConfig + without, ConfigPlanChecks: update},
				},
			})
		})
	}
}

func TestAccPlanShowsLogOfRule(t *testing.T) {
	for name, path := range hiddenLogResources {
		chain := map[string]string{
			"/ip/firewall/nat": "srcnat", "/ip/firewall/raw": "prerouting", "/ipv6/firewall/nat": "srcnat",
		}[path]
		if chain == "" {
			chain = "forward"
		}
		config := func(arguments string) string {
			return providerConfig + fmt.Sprintf("\nresource %q \"test\" {\n\taction = \"accept\"\n\tchain  = %q\n\t%s\n}\n", name, chain, arguments)
		}
		changedByHand(t, name, path, "log", "false", MikrotikItem{"log": "yes"}, config("log = true"), config(""))
	}
}
