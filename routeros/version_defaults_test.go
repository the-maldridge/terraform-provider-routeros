package routeros

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

const testBridge, testBridgePort = "routeros_interface_bridge", "routeros_interface_bridge_port"

var resourcesWithVersionDefaults = map[string]versionDefaults{testBridge: bridgeDefaults, testBridgePort: bridgePortDefaults}

func TestVersionDefaults(t *testing.T) {
	defaults := versionDefaults{
		{values: map[string]interface{}{"changed": "10", "removed": true, "same": 1}},
		{since: "7.13", values: map[string]interface{}{"changed": "", "new": "auto"}},
		{since: "7.23", values: map[string]interface{}{"removed": nil, "new": "none"}},
	}
	for version, want := range map[string]map[string]interface{}{
		"7.12.2": {"changed": "10", "removed": true, "same": 1},
		"7.13":   {"changed": "", "removed": true, "same": 1, "new": "auto"},
		"7.22.9": {"changed": "", "removed": true, "same": 1, "new": "auto"},
		"7.23.1": {"changed": "", "same": 1, "new": "none"},
	} {
		setTestRouterOSVersion(t, version)
		if got, err := defaults.current(); err != nil || !maps.Equal(got, want) {
			t.Errorf("%s: got %v (%v), want %v", version, got, err, want)
		}
	}
	setTestRouterOSVersion(t, "")
	if got, err := defaults.current(); err == nil {
		t.Errorf("without a version: got %v, want an error", got)
	}
}

// The plan can only use a default that the schema accepts, and only for a setting that is computed.
func TestVersionDefaultsMatchTheSchema(t *testing.T) {
	for resourceType, defaults := range resourcesWithVersionDefaults {
		s := Provider().ResourcesMap[resourceType].Schema
		known := map[string]bool{"admin_mac": true} // See planBridge.
		var previous uint64
		for i, entry := range defaults {
			if i > 0 {
				since, err := parseRouterOSVersion(entry.since)
				if err != nil || since <= previous {
					t.Errorf("%s: version %q is not after the version before it (%v)", resourceType, entry.since, err)
				}
				previous = since
			}
			for name, value := range entry.values {
				known[name] = true
				attribute, ok := s[name]
				if !ok || !attribute.Optional || !attribute.Computed {
					t.Errorf("%s.%s has a default, but the schema does not have it as optional and computed", resourceType, name)
					continue
				}
				if value == nil {
					continue
				}
				if value == notSet {
					if fields := s[MetaSetUnsetFields]; fields == nil || !slices.Contains(slices.Collect(maps.Keys(loadSkipFields(fields.Default.(string)))), name) {
						t.Errorf("%s.%s: the default is notSet, but the setting is not in MetaSetUnsetFields", resourceType, name)
					}
					continue
				}
				if got := schema.InternalMap(s).CoreConfigSchema().Attributes[name].Type; !got.Equals(ctyTypeOf(value)) {
					t.Errorf("%s.%s: the default %#v has the wrong type", resourceType, name, value)
				}
				if attribute.ValidateFunc != nil {
					if _, errs := attribute.ValidateFunc(value, name); len(errs) > 0 {
						t.Errorf("%s.%s: the schema does not accept the default: %v", resourceType, name, errs)
					}
				}
			}
		}
		for name, attribute := range s {
			if attribute.Optional && attribute.Computed && !reMetadataFields.MatchString(name) && !known[name] {
				t.Errorf("%s.%s is optional and computed, but it has no default", resourceType, name)
			}
		}
	}
}

func ctyTypeOf(value interface{}) cty.Type {
	switch value.(type) {
	case bool:
		return cty.Bool
	case int:
		return cty.Number
	default:
		return cty.String
	}
}

var requiredTestAttributes = map[string]map[string]cty.Value{
	testBridge:     {"name": cty.StringVal("b"), "vlan_filtering": cty.True, "igmp_snooping": cty.True, "dhcp_snooping": cty.True},
	testBridgePort: {"bridge": cty.StringVal("b"), "interface": cty.StringVal("ether3")},
}

func TestPlanOfBridgeSettings(t *testing.T) {
	null := cty.NullVal(cty.DynamicPseudoType)
	number, word := func(n int64) cty.Value { return cty.NumberIntVal(n) }, cty.StringVal

	for _, tc := range []struct {
		desc, version, resourceType, attribute string
		state, config, want                    cty.Value
	}{
		{"number", "7.24.8", testBridgePort, "pvid", number(20), null, number(1)},
		{"word", "7.24.8", testBridgePort, "frame_types", word("admit-only-vlan-tagged"), null, word("admit-all")},
		{"boolean", "7.24.8", testBridgePort, "ingress_filtering", cty.False, null, cty.True},
		{"time", "7.24.8", testBridge, "ageing_time", word("7m"), null, word("5m")},
		{"has the default", "7.24.8", testBridgePort, "pvid", number(1), null, number(1)},
		{"configured", "7.24.8", testBridgePort, "pvid", number(1), number(20), number(20)},
		{"the router does not return it", "7.24.8", testBridgePort, "trusted_ra", null, null, null},
		{"cleared by the read", "7.24.8", testBridgePort, "multicast_router", word(""), null, word("")},

		{"default before 7.13", "7.12.2", testBridgePort, "path_cost", word("99"), null, word("10")},
		{"default from 7.13 on", "7.13", testBridgePort, "path_cost", word("99"), null, cty.UnknownVal(cty.String)},
		{"number, default before 7.13", "7.12.2", testBridgePort, "internal_path_cost", number(99), null, number(10)},
		{"number, default from 7.13 on", "7.13", testBridgePort, "internal_path_cost", number(99), null, cty.UnknownVal(cty.Number)},
		{"not set", "7.13", testBridgePort, "path_cost", word(""), null, word("")},
		{"text without a default", "7.24.8", testBridge, "dhcp_agent_circuit_id", word("circuit"), null, null},

		{"before the version that removed it", "7.22.1", testBridge, "add_dhcp_option82", cty.True, null, cty.False},
		{"after the version that removed it", "7.23", testBridge, "add_dhcp_option82", cty.True, null, cty.True},
		{"before the version that added it", "7.24.8", testBridge, "arp_inspection", cty.True, null, cty.True},
		{"after the version that added it", "7.25", testBridge, "arp_inspection", cty.True, null, cty.False},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			setTestRouterOSVersion(t, tc.version)
			state, config := maps.Clone(requiredTestAttributes[tc.resourceType]), maps.Clone(requiredTestAttributes[tc.resourceType])
			state["id"] = cty.StringVal("*1")
			if !tc.state.IsNull() {
				state[tc.attribute] = tc.state
			}
			if !tc.config.IsNull() {
				config[tc.attribute] = tc.config
			}
			client := &defaultsTestClient{err: errors.New("no question is expected")}
			got, err := planAttribute(t, client, tc.resourceType, tc.attribute, state, config)
			if err != "" {
				t.Fatal(err)
			}
			want := tc.want
			if want.RawEquals(null) {
				want = cty.NullVal(attributeType(t, tc.resourceType, tc.attribute))
			}
			if !got.RawEquals(want) {
				t.Errorf("the plan sets %s to %#v, want %#v", tc.attribute, got, want)
			}
		})
	}
}

// updateTestClient is a router with one item. It accepts each update.
type updateTestClient struct {
	defaultsTestClient
	updates []MikrotikItem
}

func (c *updateTestClient) SendRequest(method crudMethod, _ *URL, item MikrotikItem, result interface{}) error {
	switch method {
	case crudRead:
		*result.(*[]MikrotikItem) = []MikrotikItem{{".id": "*1"}}
	case crudUpdate:
		c.updates = append(c.updates, item)
	default:
		return errors.New("only a normal update is expected")
	}
	return nil
}

// The apply sends the defaults in one normal update, and creates nothing on the router.
func TestApplySendsTheDefaults(t *testing.T) {
	for _, tc := range []struct {
		desc, version, resourceType string
		state                       map[string]cty.Value
		want                        MikrotikItem
	}{
		{"numbers, words and booleans", "7.24.8", testBridgePort,
			map[string]cty.Value{"pvid": cty.NumberIntVal(20), "frame_types": cty.StringVal("admit-only-vlan-tagged"), "ingress_filtering": cty.False},
			MikrotikItem{"pvid": "1", "frame-types": "admit-all", "ingress-filtering": "yes"}},
		{"a value before 7.13", "7.12.2", testBridgePort,
			map[string]cty.Value{"path_cost": cty.StringVal("99"), "internal_path_cost": cty.NumberIntVal(99)},
			MikrotikItem{"path-cost": "10", "internal-path-cost": "10"}},
		{"not set from 7.13 on", "7.24.8", testBridgePort,
			map[string]cty.Value{"path_cost": cty.StringVal("99"), "internal_path_cost": cty.NumberIntVal(99)},
			MikrotikItem{"!path-cost": "", "!internal-path-cost": ""}},
		{"text that is not set", "7.24.8", testBridge,
			map[string]cty.Value{"dhcp_agent_circuit_id": cty.StringVal("circuit")}, MikrotikItem{"!dhcp-agent-circuit-id": ""}},
		{"the name before 7.25", "7.24.8", testBridge,
			map[string]cty.Value{"last_member_interval": cty.StringVal("3s")}, MikrotikItem{"last-member-interval": "1s"}},
		{"the name from 7.25 on", "7.25.3", testBridge,
			map[string]cty.Value{"last_member_interval": cty.StringVal("3s")}, MikrotikItem{"last-member-query-interval": "1s"}},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			setTestRouterOSVersion(t, tc.version)
			client := &updateTestClient{}
			config := requiredTestAttributes[tc.resourceType]
			state := maps.Clone(config)
			maps.Copy(state, tc.state)
			state["id"] = cty.StringVal("*1")
			applyResource(t, client, tc.resourceType, state, config)

			if len(client.updates) != 1 {
				t.Fatalf("the provider sent %d updates, want 1: %v", len(client.updates), client.updates)
			}
			defaults := client.updates[0]
			delete(defaults, ".id")
			for name := range config {
				delete(defaults, SnakeToKebab(name))
			}
			if !maps.Equal(defaults, tc.want) {
				t.Errorf("the update sets %v, want %v", defaults, tc.want)
			}
		})
	}
}

// Nothing in the schema of a setting hides the change to its default.
func TestApplySendsEachDefault(t *testing.T) {
	for _, version := range []string{"7.12.2", "7.22.1", "7.25.3"} {
		setTestRouterOSVersion(t, version)
		for _, tc := range bridgeDefaultsCases {
			s := Provider().ResourcesMap[tc.resourceType].Schema
			defaults, err := resourcesWithVersionDefaults[tc.resourceType].current()
			if err != nil {
				t.Fatal(err)
			}
			for name, changed := range tc.settings {
				value, ok := defaults[name]
				if !ok {
					continue
				}
				parameter, want := testParameter(s, name), fmt.Sprint(value)
				if enabled, ok := value.(bool); ok {
					want = BoolToMikrotikJSON(enabled)
				}
				if value == notSet {
					parameter, want = "!"+parameter, ""
				}

				client := &updateTestClient{}
				config := maps.Clone(requiredTestAttributes[tc.resourceType])
				delete(config, name)
				state := maps.Clone(config)
				state["id"], state[name] = cty.StringVal("*1"), testValue(t, s[name].Type, changed)
				applyResource(t, client, tc.resourceType, state, config)

				if len(client.updates) != 1 {
					t.Fatalf("%s: %s: the provider sent %d updates, want 1", version, name, len(client.updates))
				}
				if got, ok := client.updates[0][parameter]; !ok || got != want {
					t.Errorf("%s: %s: the update has %s=%q (%t), want %q", version, name, parameter, got, ok, want)
				}
			}
		}
	}
}

func testValue(t *testing.T, valueType schema.ValueType, value string) cty.Value {
	t.Helper()
	switch valueType {
	case schema.TypeBool:
		return cty.BoolVal(value == "true")
	case schema.TypeInt:
		number, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return cty.NumberIntVal(number)
	default:
		return cty.StringVal(value)
	}
}

// The reply of RouterOS does not have a setting that is not set. The state must not keep the old value.
func TestApplyClearsWhatTheRouterDoesNotReturn(t *testing.T) {
	for _, tc := range []struct {
		resourceType string
		state        map[string]cty.Value
	}{
		{testBridgePort, map[string]cty.Value{"path_cost": cty.StringVal("99"), "internal_path_cost": cty.NumberIntVal(99)}},
		{testBridge, map[string]cty.Value{"admin_mac": cty.StringVal("02:00:00:00:00:01"), "auto_mac": cty.False, "mac_configured": cty.True}},
	} {
		setTestRouterOSVersion(t, "7.25.3")
		config := requiredTestAttributes[tc.resourceType]
		state := maps.Clone(config)
		maps.Copy(state, tc.state)
		state["id"] = cty.StringVal("*1")
		got := applyResource(t, &updateTestClient{}, tc.resourceType, state, config)
		for _, name := range []string{"path_cost", "internal_path_cost", "admin_mac"} {
			if old, ok := tc.state[name]; ok && got.GetAttr(name).RawEquals(old) {
				t.Errorf("the state keeps %s=%#v", name, old)
			}
		}
	}
}

// The update of a hotspot user profile uses a schema with a field that the plan does not have.
func TestUpdateWithFieldThatIsNotInThePlan(t *testing.T) {
	setTestRouterOSVersion(t, "7.24.8")
	client := &updateTestClient{}
	config := map[string]cty.Value{"name": cty.StringVal("profile"), "add_mac_cookie": cty.False}
	state := map[string]cty.Value{"id": cty.StringVal("*1"), "name": cty.StringVal("profile"), "add_mac_cookie": cty.True}
	applyResource(t, client, "routeros_ip_hotspot_user_profile", state, config)
	if len(client.updates) != 1 || client.updates[0]["add-mac-cookie"] != "no" {
		t.Errorf("the provider sent %v, want one update with add-mac-cookie=no", client.updates)
	}
}

// The plan of a new resource shows each computed attribute as "known after apply". Some resources, for example
// routeros_ip_service, have an ID and use ResourceUpdate during the creation, because RouterOS has the item already.
func TestUnknownInPlan(t *testing.T) {
	r := ResourceInterfaceBridgePort()
	plan := rawConfigFor(r, map[string]cty.Value{"path_cost": cty.UnknownVal(cty.String), "pvid": cty.NumberIntVal(1)})
	for _, tc := range []struct {
		name        string
		isNew, want bool
	}{{"path_cost", false, true}, {"path_cost", true, false}, {"pvid", false, false}, {"not_in_the_plan", false, false}} {
		d, err := schema.InternalMap(r.Schema).Data(&terraform.InstanceState{ID: "*1"}, &terraform.InstanceDiff{RawPlan: plan})
		if err != nil {
			t.Fatal(err)
		}
		if tc.isNew {
			d.MarkNewResource()
		}
		if got := unknownInPlan(d, tc.name); got != tc.want {
			t.Errorf("%s, new resource: %t: got %t, want %t", tc.name, tc.isNew, got, tc.want)
		}
	}
}

// Release 1.100.0 wrote the running state of a port, "true" or "false", into multicast_router.
func TestReadClearsReportedPortState(t *testing.T) {
	setTestRouterOSVersion(t, "7.24.8")
	for old, want := range map[string]string{"true": "", "false": "", "permanent": "permanent"} {
		r := ResourceInterfaceBridgePort()
		d := r.TestResourceData()
		if err := d.Set("multicast_router", old); err != nil {
			t.Fatal(err)
		}
		if diags := MikrotikResourceDataToTerraform(MikrotikItem{"multicast-router": "true"}, r.Schema, d); len(diags) > 0 {
			t.Fatal(diags)
		}
		if got := d.Get("multicast_router"); got != want {
			t.Errorf("the state had multicast_router=%q, and has %q after the read, want %q", old, got, want)
		}
	}
}

// applyResource returns the new state.
func applyResource(t *testing.T, client Client, resourceType string, state, config map[string]cty.Value) cty.Value {
	t.Helper()
	provider := NewProvider()
	provider.SetMeta(client)
	r := provider.ResourcesMap[resourceType]
	ty := r.CoreConfigSchema().ImpliedType()
	encode := func(attributes map[string]cty.Value) *tfprotov5.DynamicValue {
		raw, err := msgpack.Marshal(rawConfigFor(r, attributes), ty)
		if err != nil {
			t.Fatal(err)
		}
		return &tfprotov5.DynamicValue{MsgPack: raw}
	}
	// Terraform proposes the old value of a computed attribute that the configuration does not set.
	proposed := maps.Clone(state)
	maps.DeleteFunc(proposed, func(name string, _ cty.Value) bool {
		attribute, ok := r.Schema[name]
		return ok && !attribute.Computed
	})
	maps.Copy(proposed, config)
	server := schema.NewGRPCProviderServer(provider)
	plan, err := server.PlanResourceChange(context.Background(), &tfprotov5.PlanResourceChangeRequest{
		TypeName: resourceType, PriorState: encode(state), Config: encode(config), ProposedNewState: encode(proposed),
	})
	if err != nil || len(plan.Diagnostics) > 0 {
		t.Fatalf("plan: %v %v", err, plan.Diagnostics)
	}
	apply, err := server.ApplyResourceChange(context.Background(), &tfprotov5.ApplyResourceChangeRequest{
		TypeName: resourceType, PriorState: encode(state), Config: encode(config), PlannedState: plan.PlannedState, PlannedPrivate: plan.PlannedPrivate,
	})
	if err != nil || len(apply.Diagnostics) > 0 {
		t.Fatalf("apply: %v %v", err, apply.Diagnostics)
	}
	newState, err := msgpack.Unmarshal(apply.NewState.MsgPack, ty)
	if err != nil {
		t.Fatal(err)
	}
	return newState
}
