package routeros

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

func TestBridgeVlanIdsDiff(t *testing.T) {
	// The value the SDK uses in a raw config for something not known until apply.
	const unknown = "74D93920-ED26-11E3-AC10-0800200C9A66"

	cases := []struct {
		name    string
		old     []string
		new     []interface{}
		changed bool
	}{
		{"merged by router", []string{"20-21", "30"}, []interface{}{"20", "21", "30"}, false},
		{"split by router", []string{"20", "21"}, []interface{}{"20-21"}, false},
		{"merged to one element", []string{"100-103"}, []interface{}{"102-103", "100", "101"}, false},
		{"comma separated", []string{"20-21"}, []interface{}{"20,21"}, false},
		{"unchanged", []string{"30"}, []interface{}{"30"}, false},
		{"added", []string{"20-21"}, []interface{}{"20", "21", "22"}, true},
		{"removed", []string{"20-21", "30"}, []interface{}{"20", "30"}, true},
		{"replaced", []string{"20-21"}, []interface{}{"20", "22"}, true},
		{"unknown element", []string{"20-21"}, []interface{}{"20", "21", unknown}, true},
		{"invalid", []string{"20-21"}, []interface{}{"20", "twenty-one"}, true},
	}

	subject := &schema.Resource{Schema: map[string]*schema.Schema{
		"vlan_ids": ResourceInterfaceBridgeVlan().Schema["vlan_ids"],
	}}
	hash := schema.HashSchema(&schema.Schema{Type: schema.TypeString})

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state := &terraform.InstanceState{ID: "*1", Attributes: map[string]string{
				"id":         "*1",
				"vlan_ids.#": fmt.Sprint(len(c.old)),
			}}
			for _, id := range c.old {
				state.Attributes[fmt.Sprintf("vlan_ids.%d", hash(id))] = id
			}

			config := terraform.NewResourceConfigRaw(map[string]interface{}{"vlan_ids": c.new})
			diff, err := subject.SimpleDiff(context.Background(), state, config, nil)
			if err != nil {
				t.Fatal(err)
			}

			if changed := diff != nil && !diff.Empty(); changed != c.changed {
				t.Errorf("changed = %t, want %t. Diff: %v", changed, c.changed, diff)
			}
		})
	}
}
