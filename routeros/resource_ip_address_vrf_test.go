package routeros

import (
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

// ipAddressUpdateData simulates the ResourceData the provider receives during
// an in-place update: prior state plus a diff carrying only the changed
// attributes and the raw configuration (as set by the SDK shim on apply).
func ipAddressUpdateData(t *testing.T, res *schema.Resource, config cty.Value, stateAttrs map[string]string, changed map[string]*terraform.ResourceAttrDiff) *schema.ResourceData {
	t.Helper()

	state := &terraform.InstanceState{
		ID:         "*3",
		Attributes: stateAttrs,
	}
	diff := &terraform.InstanceDiff{
		Attributes: changed,
		RawConfig:  config,
	}

	d, err := schema.InternalMap(res.Schema).Data(state, diff)
	if err != nil {
		t.Fatalf("failed to build ResourceData: %v", err)
	}
	return d
}

// The device reports vrf=main for /ip/address, but rejects the parameter on
// write ("unknown parameter vrf"). When the user does not manage vrf, the
// provider must not write the reported value back on update.
func TestIPAddressVrfSkippedOnUpdateWhenNotInConfig(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	res := ResourceIPAddress()

	config := rawConfigFor(res, map[string]cty.Value{
		"address":   cty.StringVal("192.168.88.1/24"),
		"disabled":  cty.True,
		"interface": cty.StringVal("ether5"),
	})

	d := ipAddressUpdateData(t, res, config,
		map[string]string{
			"address":   "192.168.88.1/24",
			"disabled":  "false",
			"interface": "ether5",
			"network":   "192.168.88.0",
			"vrf":       "main",
		},
		map[string]*terraform.ResourceAttrDiff{
			"disabled": {Old: "false", New: "true"},
		},
	)

	item, _ := TerraformResourceDataToMikrotik(res.Schema, d)

	if _, ok := item["vrf"]; ok {
		t.Fatalf("vrf must not be written back when it is not set in the configuration, item: %v", item)
	}
	if got := item["disabled"]; got != "yes" {
		t.Fatalf("disabled = %v, want yes", got)
	}
	if got := item["address"]; got != "192.168.88.1/24" {
		t.Fatalf("address = %v, want 192.168.88.1/24", got)
	}
	if got := item["interface"]; got != "ether5" {
		t.Fatalf("interface = %v, want ether5", got)
	}
}

// When the user explicitly manages vrf in the configuration, the value must
// still be written to the device.
func TestIPAddressVrfSentOnUpdateWhenInConfig(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	res := ResourceIPAddress()

	config := rawConfigFor(res, map[string]cty.Value{
		"address":   cty.StringVal("192.168.88.1/24"),
		"disabled":  cty.True,
		"interface": cty.StringVal("ether5"),
		"vrf":       cty.StringVal("main"),
	})

	d := ipAddressUpdateData(t, res, config,
		map[string]string{
			"address":   "192.168.88.1/24",
			"disabled":  "false",
			"interface": "ether5",
			"vrf":       "main",
		},
		map[string]*terraform.ResourceAttrDiff{
			"disabled": {Old: "false", New: "true"},
		},
	)

	item, _ := TerraformResourceDataToMikrotik(res.Schema, d)

	if got := item["vrf"]; got != "main" {
		t.Fatalf("vrf = %v, want main (a user-managed value must be written)", got)
	}
}
