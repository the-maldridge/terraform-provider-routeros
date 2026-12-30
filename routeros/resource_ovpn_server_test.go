package routeros

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testOpenVPNServerMinVersion = "7.8"
const testOpenVPNServerListMinVersion = "7.17"
const testOpenVPNServer = "routeros_ovpn_server.server"
const testInterfaceOpenVPNServer = "routeros_interface_ovpn_server.user1"

func TestAccOpenVPNServerTest_basic(t *testing.T) {
	if !testCheckMinVersion(t, testOpenVPNServerMinVersion) {
		t.Logf("Test skipped, the minimum required version is %v", testOpenVPNServerMinVersion)
		return
	}

	wantId := regexp.MustCompile(`^interface\.ovpn-server\.server$`)
	var checkDestroy resource.TestCheckFunc
	if testCheckMinVersion(t, testOpenVPNServerListMinVersion) {
		wantId = regexp.MustCompile(`^\*[0-9A-F]+$`)
		checkDestroy = testCheckResourceDestroy("/interface/ovpn-server/server", "routeros_ovpn_server")
	}

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      checkDestroy,
				Steps: []resource.TestStep{
					{
						Config: testAccOpenVPNServerConfig(false, 1194),
						Check: resource.ComposeTestCheckFunc(
							resource.TestMatchResourceAttr(testOpenVPNServer, "id", wantId),
							resource.TestCheckResourceAttr(testOpenVPNServer, "enabled", "false"),
							resource.TestCheckResourceAttr(testOpenVPNServer, "port", "1194"),
							testResourcePrimaryInstanceId(testInterfaceOpenVPNServer),
							resource.TestCheckResourceAttr(testInterfaceOpenVPNServer, "name", "ovpn-in1"),
							resource.TestCheckResourceAttr(testInterfaceOpenVPNServer, "user", "user1"),
						),
					},
					{
						Config: testAccOpenVPNServerConfig(true, 1195),
						Check: resource.ComposeTestCheckFunc(
							resource.TestMatchResourceAttr(testOpenVPNServer, "id", wantId),
							resource.TestCheckResourceAttr(testOpenVPNServer, "enabled", "true"),
							resource.TestCheckResourceAttr(testOpenVPNServer, "port", "1195"),
						),
					},
					{
						ResourceName:      testOpenVPNServer,
						ImportState:       true,
						ImportStateId:     ".",
						ImportStateVerify: true,
					},
					// The settings of RouterOS before 7.17 stay on the router.
					{
						Config: testAccOpenVPNServerConfig(false, 1194),
						Check:  resource.TestCheckResourceAttr(testOpenVPNServer, "enabled", "false"),
					},
				},
			})

		})
	}
}

func TestAccOpenVPNServerTest_list(t *testing.T) {
	if !testCheckMinVersion(t, testOpenVPNServerListMinVersion) {
		t.Logf("Test skipped, the minimum required version is %v", testOpenVPNServerListMinVersion)
		return
	}

	const defaultServer, secondServer = "routeros_ovpn_server.default", "routeros_ovpn_server.second"
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckResourceDestroy("/interface/ovpn-server/server", "routeros_ovpn_server"),
				Steps: []resource.TestStep{
					{
						Config: testAccOpenVPNServerListConfig("second", "mschap2", "text"),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(defaultServer, "name", "ovpn-server1"),
							resource.TestCheckResourceAttr(defaultServer, "vrf", "main"),
							resource.TestCheckResourceAttr(defaultServer, "enabled", "false"),
							resource.TestCheckResourceAttr(secondServer, "name", "second"),
							resource.TestCheckResourceAttr(secondServer, "vrf", "ovpn-vrf"),
							resource.TestCheckResourceAttr(secondServer, "user_auth_method", "mschap2"),
							resource.TestCheckResourceAttr(secondServer, "comment", "text"),
							resource.TestCheckResourceAttr(secondServer, "enabled", "true"),
							resource.TestCheckResourceAttrSet(secondServer, "inactive"),
						),
					},
					{
						ResourceName:      secondServer,
						ImportState:       true,
						ImportStateId:     "second",
						ImportStateVerify: true,
					},
					{
						ResourceName:      secondServer,
						ImportState:       true,
						ImportStateVerify: true,
					},
					{
						Config: testAccOpenVPNServerListConfig("renamed", "pap", ""),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(secondServer, "name", "renamed"),
							resource.TestCheckResourceAttr(secondServer, "user_auth_method", "pap"),
							resource.TestCheckResourceAttr(secondServer, "comment", ""),
							resource.TestCheckResourceAttr(defaultServer, "name", "ovpn-server1"),
						),
					},
				},
			})
		})
	}
}

func TestAccOpenVPNServerTest_pushRoutesIpv6(t *testing.T) {
	const minVersion = "7.21"
	if !testCheckMinVersion(t, minVersion) {
		t.Logf("Test skipped, the minimum required version is %v", minVersion)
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
				CheckDestroy:      testCheckResourceDestroy("/interface/ovpn-server/server", "routeros_ovpn_server"),
				Steps: []resource.TestStep{
					{
						Config: providerConfig + `
resource "routeros_ovpn_server" "server" {
	push_routes_ipv6 = ["2001:db8:1::/64", "2001:db8:2::/64"]
}`,
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckResourceAttr(testOpenVPNServer, "push_routes_ipv6.#", "2"),
							resource.TestCheckTypeSetElemAttr(testOpenVPNServer, "push_routes_ipv6.*", "2001:db8:1::/64"),
							resource.TestCheckTypeSetElemAttr(testOpenVPNServer, "push_routes_ipv6.*", "2001:db8:2::/64"),
						),
					},
					{
						Config: providerConfig + `
resource "routeros_ovpn_server" "server" {
	push_routes_ipv6 = []
}`,
						Check: resource.TestCheckResourceAttr(testOpenVPNServer, "push_routes_ipv6.#", "0"),
					},
				},
			})
		})
	}
}

// Complex test for OpenVPN server resources.
func testAccOpenVPNServerConfig(enabled bool, port int) string {
	return providerConfig + fmt.Sprintf(`
	resource "routeros_system_certificate" "ovpn_ca" {
		name        = "OpenVPN-Root-CA"
		common_name = "OpenVPN Root CA"
		key_size    = "prime256v1"
		key_usage   = ["key-cert-sign", "crl-sign"]
		trusted     = true
		sign {
		}
	  }

	  resource "routeros_system_certificate" "ovpn_server_crt" {
		name        = "OpenVPN-Server-Certificate"
		common_name = "Mikrotik OpenVPN"
		key_size    = "prime256v1"
		key_usage   = ["digital-signature", "key-encipherment", "tls-server"]
		sign {
		  ca = routeros_system_certificate.ovpn_ca.name
		}
	  }

	  resource "routeros_ovpn_server" "server" {
		enabled          = %v
		port             = %v
		certificate      = routeros_system_certificate.ovpn_server_crt.name
		auth             = ["sha256", "sha512"]
		redirect_gateway = ["def1", "ipv6"]
		tls_version      = "only-1.2"
	  }

	  # The resource should be created only after the OpenVPN server is enabled!
      resource "routeros_interface_ovpn_server" "user1" {
        name       = "ovpn-in1"
        user       = "user1"
        depends_on = [routeros_ovpn_server.server]
      }
`, enabled, port)
}

func testAccOpenVPNServerListConfig(name, userAuthMethod, comment string) string {
	return providerConfig + fmt.Sprintf(`
resource "routeros_ip_vrf" "vrf" {
	name       = "ovpn-vrf"
	interfaces = ["none"]
}

resource "routeros_ovpn_server" "default" {
}

resource "routeros_ovpn_server" "second" {
	name             = %q
	vrf              = routeros_ip_vrf.vrf.name
	user_auth_method = %q
	comment          = %q
	enabled          = true
}
`, name, userAuthMethod, comment)
}
