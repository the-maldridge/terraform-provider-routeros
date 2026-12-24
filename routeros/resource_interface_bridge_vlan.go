package routeros

import (
	"maps"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

/*
[
  {
    ".id": "*1",
    "bridge": "bridge",
    "comment": "Management",
    "current-tagged": "bridge,ether2,ether3",
    "current-untagged": "",
    "disabled": "false",
    "dynamic": "false",
    "tagged": "ether2,ether4,ether5,bridge,ether3",
    "untagged": "",
    "vlan-ids": "2"
  },
  {...}
]
*/

// ResourceInterfaceBridgeVlan https://wiki.mikrotik.com/wiki/Manual:Interface/Bridge#Bridge_VLAN_Filtering
func ResourceInterfaceBridgeVlan() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/interface/bridge/vlan"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("debug_info"),

		"bridge": {
			Type:        schema.TypeString,
			Required:    true,
			Description: "The bridge interface which the respective VLAN entry is intended for.",
		},
		KeyComment: PropCommentRw,
		"current_tagged": {
			Type:     schema.TypeList,
			Computed: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
		},
		"current_untagged": {
			Type:     schema.TypeList,
			Computed: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
		},
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		KeyManaged:  PropManagedRo,
		"mvrp_forbidden": {
			Type:     schema.TypeList,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description:      "Ports that ignore all MRP messages and remains Not Registered (MT), as well as disables applicant from declaring specific VLAN ID (available since RouterOS 7.15).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"tagged": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description: "Interface list with a VLAN tag adding action in egress. This setting accepts comma " +
				"separated values. E.g. tagged=ether1,ether2.",
		},
		"untagged": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description: "Interface list with a VLAN tag removing action in egress. This setting accepts comma " +
				"separated values. E.g. untagged=ether3,ether4",
		},
		"vlan_ids": {
			Type:     schema.TypeSet,
			Required: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
			},
			Description: "The list of VLAN IDs for certain port configuration. This setting accepts VLAN ID range " +
				"as well as comma separated values. E.g. `vlan-ids=[\"100-115\",\"120\",\"122\",\"128-130\"]`.",
			DiffSuppressFunc: sameVlanIds,
		},
	}

	return &schema.Resource{
		CreateContext: DefaultCreate(resSchema),
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultDelete(resSchema),
		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema:        resSchema,
		SchemaVersion: 1,
		StateUpgraders: []schema.StateUpgrader{
			{
				Type:    ResourceInterfaceBridgeVlanV0().CoreConfigSchema().ImpliedType(),
				Upgrade: stateMigrationScalarToList("vlan_ids"),
				Version: 0,
			},
		},
	}
}

// sameVlanIds suppresses differences in how a list of VLAN IDs is written. RouterOS reports
// adjacent IDs as a range, so "20" and "21" come back as "20-21".
func sameVlanIds(_, _, _ string, d *schema.ResourceData) bool {
	o, n := d.GetChange("vlan_ids")
	oldIds, oldOk := expandVlanIds(o.(*schema.Set).List())
	newIds, newOk := expandVlanIds(n.(*schema.Set).List())
	return oldOk && newOk && maps.Equal(oldIds, newIds)
}

// expandVlanIds returns every VLAN ID covered by a list of IDs and ranges. The second result is
// false if the list is empty or holds something that cannot be expanded.
func expandVlanIds(list []interface{}) (map[int]struct{}, bool) {
	ids := map[int]struct{}{}
	for _, item := range list {
		for _, part := range strings.Split(item.(string), ",") {
			first, last, isRange := strings.Cut(strings.TrimSpace(part), "-")
			if !isRange {
				last = first
			}
			from, err := strconv.Atoi(first)
			if err != nil {
				return nil, false
			}
			to, err := strconv.Atoi(last)
			if err != nil || from < 1 || to > 4095 || from > to {
				return nil, false
			}
			for id := from; id <= to; id++ {
				ids[id] = struct{}{}
			}
		}
	}
	return ids, len(ids) > 0
}
