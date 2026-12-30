package routeros

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestIpIpsecKeySize(t *testing.T) {
	r := ResourceIpIpsecKey()

	for _, tc := range []struct {
		desc    string
		current int
		new     int64
		wantErr bool
	}{
		{"new key, 512", 0, 512, true},
		{"new key, 1024", 0, 1024, true},
		{"new key, 2048", 0, 2048, false},
		{"new key, 3072", 0, 3072, true},
		{"new key, 4096", 0, 4096, false},
		{"new key, 8192", 0, 8192, false},
		{"existing key, 1024", 1024, 1024, false},
		{"replaced key, 1024 to 2048", 1024, 2048, false},
		{"replaced key, 2048 to 1024", 2048, 1024, true},
		{"replaced key, 2048 to 8192", 2048, 8192, false},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			raw := rawConfigFor(r, map[string]cty.Value{"name": cty.StringVal("key"), "key_size": cty.NumberIntVal(tc.new)})
			state := &terraform.InstanceState{RawConfig: raw}
			if tc.current != 0 {
				state.ID = "*1"
				state.Attributes = map[string]string{"id": "*1", "name": "key", "key_size": strconv.Itoa(tc.current)}
			}
			config := terraform.NewResourceConfigShimmed(raw, r.CoreConfigSchema())

			diags := r.Validate(config)
			_, err := r.SimpleDiff(context.Background(), state, config, nil)
			if gotErr := diags.HasError() || err != nil; gotErr != tc.wantErr {
				t.Errorf("validation = %v, plan error = %v, want an error: %v", diags, err, tc.wantErr)
			}
		})
	}
}

func TestAccIpIpsecKeyTest_size(t *testing.T) {
	menu := "/ip/ipsec/key"
	if testCheckMinVersion(t, "7.20") {
		menu = "/ip/ipsec/key/rsa"
	}
	config := func(size int) string {
		return fmt.Sprintf(`%v

resource "routeros_ip_ipsec_key" "test" {
  name     = "test-key-size"
  key_size = %v
}
`, providerConfig, size)
	}
	cannotGenerate := regexp.MustCompile("cannot generate a key with")

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckResourceDestroy(menu, "routeros_ip_ipsec_key"),
				Steps: []resource.TestStep{
					{Config: config(1024), PlanOnly: true, ExpectError: cannotGenerate},
					{Config: config(4096), Check: resource.TestCheckResourceAttr(testIpIpsecKey, "key_size", "4096")},
					{Config: config(1024), PlanOnly: true, ExpectError: cannotGenerate},
				},
			})
		})
	}
}
