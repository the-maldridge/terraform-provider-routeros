package routeros

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testIpSSHServerSettings = "routeros_ip_ssh_server.test"

func TestAccIpSSHServerSettingsTest_basic(t *testing.T) {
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
						Config: testAccIpSSHServerSettingsConfig(true, "both", 1024),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpSSHServerSettings),
							resource.TestCheckResourceAttr(testIpSSHServerSettings, "strong_crypto", "true"),
							resource.TestCheckResourceAttr(testIpSSHServerSettings, "forwarding_enabled", "both"),
							resource.TestCheckResourceAttr(testIpSSHServerSettings, "host_key_size", "1024"),
						),
					},
					{
						Config: testAccIpSSHServerSettingsConfig(false, "no", 2048),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testIpSSHServerSettings, "strong_crypto", "false"),
							resource.TestCheckResourceAttr(testIpSSHServerSettings, "forwarding_enabled", "no"),
							resource.TestCheckResourceAttr(testIpSSHServerSettings, "host_key_size", "2048"),
						),
					},
				},
			})
		})
	}
}

func testAccIpSSHServerSettingsConfig(b bool, fwd string, kSize int) string {
	return fmt.Sprintf(`%v

resource "routeros_ip_ssh_server" "test" {
	strong_crypto               = %v
	forwarding_enabled          = "%v"
	host_key_size               = %v
}
`, providerConfig, b, fwd, kSize)
}

func TestAccIpSSHServerSettingsTest_passwordAuthentication(t *testing.T) {
	if !testCheckMinVersion(t, "7.21") {
		t.Logf("Test skipped, the minimum required version is %v", "7.21")
		return
	}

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
						Config: testAccIpSSHServerPasswordAuthenticationConfig("no"),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testIpSSHServerSettings, "password_authentication", "no"),
						),
					},
					{
						Config: testAccIpSSHServerPasswordAuthenticationConfig("yes-if-no-key"),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testIpSSHServerSettings, "password_authentication", "yes-if-no-key"),
						),
					},
				},
			})
		})
	}
}

func testAccIpSSHServerPasswordAuthenticationConfig(pa string) string {
	return fmt.Sprintf(`%v

resource "routeros_ip_ssh_server" "test" {
	strong_crypto           = true
	password_authentication = "%v"
}
`, providerConfig, pa)
}

func TestCheckIpSSHServerPasswordLogin(t *testing.T) {
	originalVersion := RouterOSVersion
	defer func() {
		RouterOSVersion = originalVersion
	}()

	tests := []struct {
		name    string
		version string
		oldSet  bool
		newSet  bool
		wantErr bool
	}{
		{"neither set, unknown version", "", false, false, false},
		{"old attr, old ROS", "7.20.8", true, false, false},
		{"old attr, new ROS", "7.21", true, false, true},
		{"new attr, new ROS", "7.21.1", false, true, false},
		{"new attr, old ROS", "7.20.8", false, true, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RouterOSVersion = tt.version

			diags := checkIpSSHServerPasswordLogin(tt.oldSet, tt.newSet)
			if diags.HasError() != tt.wantErr {
				t.Fatalf("checkIpSSHServerPasswordLogin() = %v, wantErr %v", diags, tt.wantErr)
			}
		})
	}
}
