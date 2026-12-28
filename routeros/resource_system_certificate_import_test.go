package routeros

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testSystemCertificatesImportAddress = "routeros_system_certificate.external"

func TestAccSystemCertificatesTest_import(t *testing.T) {
	// ROS 7.12.x does not return IDs for created files.
	if !testCheckMinVersion(t, testFileMinVersion) {
		t.Logf("Test skipped, the minimum required version is %v", testFileMinVersion)
		return
	}

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			var externalCrt MikrotikItem

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckResourceDestroy("/certificate", "routeros_system_certificate"),
				Steps: []resource.TestStep{
					{
						PreConfig: func() { testSystemCertificatesUploadFiles(t) },
						Config:    testAccSystemCertificatesImportConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testSystemCertificatesImportAddress),
							// external_crt
							testCheckResourceExists("routeros_system_certificate.external", "/certificate", &externalCrt),
							testCheckMikrotikItemAttr("routeros_system_certificate.external", &externalCrt, "name", "external.crt"),
							resource.TestCheckResourceAttr("routeros_system_certificate.external", "name", "external.crt"),
							resource.TestCheckResourceAttr("routeros_system_certificate.external", "common_name", "External Certificate"),
							resource.TestCheckResourceAttr("routeros_system_certificate.external", "private_key", "true"),
						),
					},
				},
			})

		})
	}
}

// RouterOS trusts an imported certificate by default.
func TestAccSystemCertificatesTest_importNotTrusted(t *testing.T) {
	// ROS 7.12.x does not return IDs for created files.
	if !testCheckMinVersion(t, testFileMinVersion) {
		t.Logf("Test skipped, the minimum required version is %v", testFileMinVersion)
		return
	}

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			var cert MikrotikItem

			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckResourceDestroy("/certificate", "routeros_system_certificate"),
				Steps: []resource.TestStep{
					{
						PreConfig: func() { testSystemCertificatesUploadFiles(t) },
						Config: providerConfig + `
data "routeros_x509" "cert" {
	data = <<EOT
` + testSystemCertificatesImportCert + `EOT
}

resource "routeros_system_certificate" "external" {
	name        = "not-trusted.crt"
	common_name = data.routeros_x509.cert.common_name
	trusted     = false
	import {
		cert_file_name = "external.crt"
		key_file_name  = "external.key"
		passphrase     = "11111111"
	}
}
`,
						Check: resource.ComposeTestCheckFunc(
							testCheckResourceExists(testSystemCertificatesImportAddress, "/certificate", &cert),
							testCheckMikrotikItemAttr(testSystemCertificatesImportAddress, &cert, "trusted", "false"),
							testCheckMikrotikItemAttr(testSystemCertificatesImportAddress, &cert, "private-key", "true"),
							resource.TestCheckResourceAttr(testSystemCertificatesImportAddress, "trusted", "false"),
						),
					},
				},
			})
		})
	}
}

const testSystemCertificatesImportCert = `-----BEGIN CERTIFICATE-----
MIIBlTCCATugAwIBAgIINLsws71B5zIwCgYIKoZIzj0EAwIwHzEdMBsGA1UEAwwU
RXh0ZXJuYWwgQ2VydGlmaWNhdGUwHhcNMjQwNTE3MjEyOTUzWhcNMjUwNTE3MjEy
OTUzWjAfMR0wGwYDVQQDDBRFeHRlcm5hbCBDZXJ0aWZpY2F0ZTBZMBMGByqGSM49
AgEGCCqGSM49AwEHA0IABKE1g0Qj4ujIold9tklu2z4BUu/K7xDFF5YmedtOfJyM
1/80APNboqn71y4m4XNE1JNtQuR2bSZPHVrzODkR16ujYTBfMA8GA1UdEwEB/wQF
MAMBAf8wDgYDVR0PAQH/BAQDAgG2MB0GA1UdJQQWMBQGCCsGAQUFBwMBBggrBgEF
BQcDAjAdBgNVHQ4EFgQUNXd5bvluIV9YAhGc5yMHc6OzXpMwCgYIKoZIzj0EAwID
SAAwRQIhAODte/qS6CE30cvnQpxP/ObWBPIPZnHtkFHIIC1AOSXwAiBGCGQE+aJY
W72Rw0Y1ckvlt6sU0urkzGuj5wxVF/gSYA==
-----END CERTIFICATE-----
`

const testSystemCertificatesImportKey = `-----BEGIN ENCRYPTED PRIVATE KEY-----
MIHeMEkGCSqGSIb3DQEFDTA8MBsGCSqGSIb3DQEFDDAOBAiy/wEW6/MglgICCAAw
HQYJYIZIAWUDBAEqBBD6v8dLA2FjPn62Xz57pcu9BIGQhclivPw1eC2b14ea58Tw
nzDdbYN6/yUiMqapW2xZaT7ZFnbEai4n9/utgtEDnfKHlZvZj2kRhvYoWrvTkt/W
1mkd5d/runsn+B5GO+CMHFHh4t41WMpZysmg+iP8FiiehOQEsWyEZFaedxfYYtSL
Sk+abxJ+NMQoh+S5d73niu1CO8uqQjOd8BoSOurURsOh
-----END ENCRYPTED PRIVATE KEY-----
`

// testSystemCertificatesUploadFiles puts the source files on the router outside of Terraform. RouterOS
// may delete them during the import, which must not show up as a change in the plan.
func testSystemCertificatesUploadFiles(t *testing.T) {
	ctx := context.Background()

	provider := Provider()
	config := terraform.NewResourceConfigRaw(map[string]interface{}{"insecure": true})
	if diags := provider.Configure(ctx, config); diags.HasError() {
		t.Fatalf("provider configuration: %v", diags)
	}
	client := provider.Meta().(Client)

	remove := func(name string) {
		files, err := ReadItems(&ItemId{Name, name}, "/file", client)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range *files {
			if diags := fileDelete(ctx, file.GetID(Id), client); diags.HasError() {
				t.Fatalf("removing file %v: %v", name, diags)
			}
		}
	}

	for name, contents := range map[string]string{
		"external.crt": testSystemCertificatesImportCert,
		"external.key": testSystemCertificatesImportKey,
	} {
		remove(name)
		if _, diags := fileCreate(ctx, name, contents, client); diags.HasError() {
			t.Fatalf("uploading file %v: %v", name, diags)
		}
		t.Cleanup(func() { remove(name) })
	}
}

func testAccSystemCertificatesImportConfig() string {
	return providerConfig + `
data "routeros_x509" "cert" {
	data = <<EOT
` + testSystemCertificatesImportCert + `EOT
}

resource "routeros_system_certificate" "external" {
	name        = "external.crt"
	common_name = data.routeros_x509.cert.common_name
	import {
		cert_file_name  = "external.crt"
		key_file_name   = "external.key"
		passphrase      = "11111111"
	}
}
`
}
