package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const testIpIpsecKey = "routeros_ip_ipsec_key.test"

func TestAccIpIpsecKeyTest_basic(t *testing.T) {
	menu := "/ip/ipsec/key"
	if testCheckMinVersion(t, "7.20") {
		menu = "/ip/ipsec/key/rsa"
	}

	// t.Parallel()
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			sameId := statecheck.CompareValue(compare.ValuesSame())
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckResourceDestroy(menu, "routeros_ip_ipsec_key"),
				Steps: []resource.TestStep{
					{
						Config: testAccIpIpsecKeyConfig("test-key"),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpIpsecKey),
							resource.TestCheckResourceAttr(testIpIpsecKey, "name", "test-key"),
							resource.TestCheckResourceAttr(testIpIpsecKey, "key_size", "2048"),
						),
						ConfigStateChecks: []statecheck.StateCheck{
							sameId.AddStateValue(testIpIpsecKey, tfjsonpath.New("id")),
						},
					},
					{
						ResourceName:      testIpIpsecKey,
						ImportState:       true,
						ImportStateId:     "test-key",
						ImportStateVerify: true,
					},
					{
						Config: testAccIpIpsecKeyConfig("renamed-key"),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testIpIpsecKey, "name", "renamed-key"),
							resource.TestCheckResourceAttr(testIpIpsecKey, "key_size", "2048"),
						),
						ConfigStateChecks: []statecheck.StateCheck{
							sameId.AddStateValue(testIpIpsecKey, tfjsonpath.New("id")),
						},
					},
				},
			})
		})
	}
}

func testAccIpIpsecKeyConfig(name string) string {
	return fmt.Sprintf(`%v

resource "routeros_ip_ipsec_key" "test" {
  name     = %q
  key_size = 2048
}
`, providerConfig, name)
}
