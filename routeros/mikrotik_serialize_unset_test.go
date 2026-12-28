package routeros

import (
	"context"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// A field that is removed from the configuration is unset on the router. A rule that gets dscp=0 instead matches only
// the traffic with DSCP 0.
func TestRemovedFieldIsUnset(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	samples := map[schema.ValueType]string{schema.TypeBool: "true", schema.TypeInt: "1", schema.TypeString: "set"}

	fields := 0
	for name, r := range Provider().ResourcesMap {
		list, ok := r.Schema[MetaSetUnsetFields]
		if !ok {
			continue
		}
		for field := range loadSkipFields(list.Default.(string)) {
			attribute, ok := r.Schema[field]
			if !ok || !attribute.Optional || attribute.Computed || samples[attribute.Type] == "" {
				continue
			}
			fields++

			t.Run(name+"/"+field, func(t *testing.T) {
				s := schema.InternalMap(r.Schema)
				old := samples[attribute.Type]
				state := &terraform.InstanceState{ID: "*1", Attributes: map[string]string{field: old}, RawConfig: rawConfigFor(r, nil)}

				if _, ok := firewallResources[name]; ok || name == "routeros_interface_bridge_filter" {
					plan, err := s.Diff(context.Background(), state, terraform.NewResourceConfigRaw(nil), nil, nil, false)
					if err != nil {
						t.Fatal(err)
					}
					if plan == nil || plan.Attributes[field] == nil {
						t.Errorf("the plan does not show that %v was removed", field)
					}
				}

				d, err := s.Data(state, &terraform.InstanceDiff{
					Attributes: map[string]*terraform.ResourceAttrDiff{field: {Old: old, NewRemoved: true}}, RawConfig: state.RawConfig,
				})
				if err != nil {
					t.Fatal(err)
				}

				item, _ := TerraformResourceDataToMikrotik(r.Schema, d)

				if value, ok := item[SnakeToKebab(field)]; ok {
					t.Errorf("the request sets %v to %q, want it unset", field, value)
				}
				if _, ok := item["!"+SnakeToKebab(field)]; !ok {
					t.Errorf("the request does not unset %v: %v", field, item)
				}
			})
		}
	}
	if fields == 0 {
		t.Fatal("no resource has set/unset fields")
	}
}

// 0 is a valid value for a number such as dscp.
func TestNumberZeroIsSent(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	r := Provider().ResourcesMap["routeros_ip_firewall_filter"]
	d, err := schema.InternalMap(r.Schema).Data(
		&terraform.InstanceState{ID: "*1", Attributes: map[string]string{"dscp": "10"}},
		&terraform.InstanceDiff{
			Attributes: map[string]*terraform.ResourceAttrDiff{"dscp": {Old: "10", New: "0"}},
			RawConfig:  rawConfigFor(r, map[string]cty.Value{"dscp": cty.NumberIntVal(0)}),
		})
	if err != nil {
		t.Fatal(err)
	}

	item, _ := TerraformResourceDataToMikrotik(r.Schema, d)

	if item["dscp"] != "0" {
		t.Errorf("the request holds dscp=%q, want 0: %v", item["dscp"], item)
	}
}
