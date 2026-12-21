package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testIpCloudAddress = "routeros_ip_cloud.test"

func TestAccIpCloudTest_basic(t *testing.T) {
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
						Config: testAccIpCloudConfig(0),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpCloudAddress),
							resource.TestCheckResourceAttr(testIpCloudAddress, "ddns_update_interval", "none"),
						),
					},
					{
						Config: testAccIpCloudConfig(1),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpCloudAddress),
							resource.TestCheckResourceAttr(testIpCloudAddress, "ddns_update_interval", "15m"),
						),
					},
					{
						Config: testAccIpCloudConfig(2),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpCloudAddress),
							resource.TestCheckResourceAttr(testIpCloudAddress, "ddns_update_interval", "10m"),
						),
					},
					{
						Config: testAccIpCloudConfig(3),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testIpCloudAddress),
							resource.TestCheckResourceAttr(testIpCloudAddress, "ddns_update_interval", "none"),
						),
					},
				},
			})
		})
	}
}

func testAccIpCloudConfig(n int) string {
	var conf = []string{
		`
resource "routeros_ip_cloud" "test" {
  ddns_enabled         = "true"
  ddns_update_interval = "none"
}`,
		`
resource "routeros_ip_cloud" "test" {
  ddns_enabled         = "true"
  ddns_update_interval = "15m"
}`,
		`
resource "routeros_ip_cloud" "test" {
  ddns_enabled         = "true"
  ddns_update_interval = "600"
}`,
		`
resource "routeros_ip_cloud" "test" {
  ddns_enabled = "true"
}`,
	}
	return providerConfig + conf[n]
}

func TestCheckIpCloudDdnsEnabled(t *testing.T) {
	originalVersion := RouterOSVersion
	defer func() {
		RouterOSVersion = originalVersion
	}()

	tests := []struct {
		name    string
		version string
		value   string
		wantErr bool
	}{
		{"yes, unknown version", "", "yes", false},
		{"true, new ROS", "7.25.3", "true", false},
		{"no, old ROS", "7.16.2", "no", false},
		{"false, old ROS", "7.16.2", "false", false},
		{"no, new ROS", "7.17", "no", true},
		{"false, new ROS", "7.25.3", "false", true},
		{"auto, new ROS", "7.17", "auto", false},
		{"auto, old ROS", "7.16.2", "auto", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RouterOSVersion = tt.version

			diags := checkIpCloudDdnsEnabled(tt.value)
			if diags.HasError() != tt.wantErr {
				t.Fatalf("checkIpCloudDdnsEnabled(%q) = %v, wantErr %v", tt.value, diags, tt.wantErr)
			}
		})
	}
}
