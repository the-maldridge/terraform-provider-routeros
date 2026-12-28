package routeros

import (
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestIpServiceNames(t *testing.T) {
	validate := ResourceIpService().Schema["numbers"].ValidateDiagFunc
	for name, valid := range map[string]bool{
		"api": true, "api-ssl": true, "ftp": true, "reverse-proxy": true, "ssh": true, "telnet": true, "winbox": true,
		"www": true, "www-ssl": true,
		// RouterOS lists dhcp in /ip/service, but only as a dynamic row, which nobody can change.
		"dhcp": false, "reverse_proxy": false, "": false,
	} {
		if diags := validate(name, cty.Path{}); diags.HasError() == valid {
			t.Errorf("%q: valid = %v, want %v", name, !valid, valid)
		}
	}
}

// RouterOS also lists a dynamic row with the name reverse-proxy, which keeps the default port.
func TestAccIpServiceTest_reverseProxy(t *testing.T) {
	if !testCheckMinVersion(t, "7.22") {
		t.Logf("Test skipped, the minimum required version is %v", "7.22")
		return
	}
	const address = "routeros_ip_service.reverse_proxy"
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: providerConfig + `
resource "routeros_ip_service" "reverse_proxy" {
	numbers  = "reverse-proxy"
	port     = 8444
	disabled = true
}
`,
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(address, "name", "reverse-proxy"),
							resource.TestCheckResourceAttr(address, "port", "8444"),
							resource.TestCheckResourceAttr(address, "disabled", "true"),
						),
					},
					{ResourceName: address, ImportState: true, ImportStateId: "reverse-proxy", ImportStateVerify: true},
				},
			})
		})
	}
}
