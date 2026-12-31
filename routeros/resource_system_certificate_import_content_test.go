package routeros

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

type newFile struct {
	contents string
	reads    int
	listed   bool
}

type importedCertificate struct {
	contents string
	row      MikrotikItem
}

// importTestClient treats a new file as RouterOS does. It lists the file at a later read of /file, and an import before
// that fails for a certificate, but reports success for a key. The reply of REST to the creation is the listed file.
// RouterOS also reports success when it does not import a certificate or a key from a file.
type importTestClient struct {
	transport TransportType
	// emptyReply is the reply to the creation from RouterOS 7.12, over the API and REST.
	emptyReply bool
	// lateReads is the number of reads of /file that do not show the file with its full size.
	lateReads int
	// sizeLimit is the number of bytes that a file can have. RouterOS creates an empty file for more bytes.
	sizeLimit int

	// undeletable is the ID of a certificate that RouterOS does not delete.
	undeletable string

	files             map[string]*newFile
	fileReads         int
	certificates      []*importedCertificate
	lastCertificateId int
}

func (c *importTestClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }
func (c *importTestClient) GetTransport() TransportType  { return c.transport }

func (c *importTestClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	query := strings.Join(url.Query, " ")
	switch {
	case method == crudCreate && url.Path == "/file":
		reply, err := c.createFile(item["name"], item["contents"])
		maps.Copy(*result.(*MikrotikItem), reply)
		return err
	case method == crudRead && url.Path == "/file":
		*result.(*[]MikrotikItem) = c.readFiles(query)
	case method == crudRemove && strings.HasPrefix(url.Path, "/file"):
		name := strings.TrimPrefix(strings.TrimPrefix(item[".id"]+query, "=.id="), "*")
		if _, ok := c.files[name]; !ok {
			return errors.New("no such item")
		}
		delete(c.files, name)
	case method == crudImport:
		return c.importFile(item)
	case method == crudRead && url.Path == "/certificate":
		for _, certificate := range c.certificates {
			if query == "" || strings.HasSuffix(query, "="+certificate.row["name"]) || strings.HasSuffix(query, "="+certificate.row[".id"]) {
				*result.(*[]MikrotikItem) = append(*result.(*[]MikrotikItem), certificate.row)
			}
		}
	case strings.HasPrefix(url.Path, "/certificate"):
		_, number, _ := strings.Cut(url.Path+query+item[".id"]+item["numbers"], "*")
		return c.changeCertificate(method, "*"+number, item)
	default:
		return fmt.Errorf("unexpected request %v %v", method, url)
	}
	return nil
}

func (c *importTestClient) createFile(name, contents string) (MikrotikItem, error) {
	if c.files == nil {
		c.files = map[string]*newFile{}
	}
	if c.sizeLimit > 0 && len(contents) > c.sizeLimit {
		c.files[name] = &newFile{}
		return nil, errors.New("from RouterOS device: data too long")
	}
	file := &newFile{contents: contents}
	c.files[name] = file
	switch {
	case c.emptyReply:
		return nil, nil
	case c.transport == TransportREST:
		file.listed = true
		return MikrotikItem{".id": "*" + name, "name": name, "size": fmt.Sprint(len(contents))}, nil
	default:
		return MikrotikItem{"ret": "*" + name}, nil
	}
}

func (c *importTestClient) readFiles(query string) []MikrotikItem {
	c.fileReads++
	var rows []MikrotikItem
	for name, file := range c.files {
		if !strings.HasSuffix(query, "name="+name) {
			continue
		}
		file.reads++
		switch {
		case file.reads > c.lateReads:
			file.listed = true
			rows = append(rows, MikrotikItem{".id": "*" + name, "name": name, "size": fmt.Sprint(len(file.contents))})
		case file.reads == c.lateReads && file.contents != "":
			rows = append(rows, MikrotikItem{".id": "*" + name, "name": name, "size": "0"})
		}
	}
	return rows
}

func (c *importTestClient) importFile(item MikrotikItem) error {
	file, ok := c.files[item["file-name"]]
	isKey := ok && strings.Contains(file.contents, "PRIVATE KEY")
	switch {
	case !ok || !file.listed && !isKey:
		return errors.New("from RouterOS device: input does not match any value of file-name")
	case file.listed && isKey && item["passphrase"] == "11111111":
		for _, certificate := range c.certificates {
			if certificate.contents == testSystemCertificatesImportCert {
				certificate.row["private-key"] = "true"
			}
		}
		delete(c.files, item["file-name"])
	case file.listed:
		return c.importCertificates(item["name"], file.contents)
	}
	return nil
}

// importCertificates adds each certificate that the router does not have. RouterOS 7.19 and later give all of them the
// same name, older versions add a number to the name from the second new certificate on.
func (c *importTestClient) importCertificates(name, contents string) error {
	sameName, err := routerOSVersionAtLeast("7.19")
	if err != nil {
		return err
	}
	added := 0
	for _, certificate := range strings.SplitAfter(contents, "END CERTIFICATE-----\n") {
		if !strings.Contains(certificate, "BEGIN CERTIFICATE") {
			continue
		}
		rowName := name
		if added > 0 && !sameName {
			rowName = fmt.Sprintf("%s_%d", name, added)
		}
		if c.addCertificate(rowName, certificate) {
			added++
		}
	}
	return nil
}

// addCertificate returns false if the router has the certificate. A test certificate consists of the fields that RouterOS
// reports for it, for example "common-name=Root skid=root". Any other certificate is testSystemCertificatesImportCert.
func (c *importTestClient) addCertificate(name, contents string) bool {
	for _, certificate := range c.certificates {
		if certificate.contents == contents {
			return false
		}
	}
	c.lastCertificateId++
	row := MikrotikItem{".id": fmt.Sprintf("*%d", c.lastCertificateId), "name": name, "private-key": "false", "trusted": "true"}
	fields := contents
	if contents == testSystemCertificatesImportCert {
		row["common-name"] = "External Certificate"
		fields = "akid=intermediate issuer=CN=Intermediate"
	}
	for _, word := range strings.Fields(fields) {
		if field, value, ok := strings.Cut(word, "="); ok {
			row[field] = value
		}
	}
	// RouterOS 7.21 and later treat a certificate as issued by the router if they have the private key of its issuer.
	if ok, _ := routerOSVersionAtLeast("7.21"); ok {
		for _, issuer := range c.certificates {
			if issuer.row["private-key"] == "true" && issuer.row["skid"] == row["akid"] {
				row["ca"] = issuer.row["name"]
			}
		}
	}
	c.certificates = append(c.certificates, &importedCertificate{contents, row})
	return true
}

func (c *importTestClient) changeCertificate(method crudMethod, id string, item MikrotikItem) error {
	i := slices.IndexFunc(c.certificates, func(certificate *importedCertificate) bool { return certificate.row[".id"] == id })
	switch {
	case i < 0:
		return errors.New("no such item")
	case method == crudUpdate:
		c.certificates[i].row["trusted"] = BoolFromMikrotikJSONStr(item["trusted"])
	case method == crudRevoke:
		c.certificates[i].row["revoked"] = "true"
	case id == c.undeletable:
		return errors.New("from RouterOS device: failure: cannot delete")
	case method == crudRemove || method == crudDelete:
		deleted := c.certificates[i].row
		c.certificates = slices.Delete(c.certificates, i, i+1)
		// RouterOS 7.21 and later also delete the certificates that they treat as issued by this one.
		c.certificates = slices.DeleteFunc(c.certificates, func(certificate *importedCertificate) bool {
			return certificate.row["ca"] != "" && certificate.row["akid"] == deleted["skid"]
		})
	default:
		return fmt.Errorf("unexpected request %v for the certificate %v", method, id)
	}
	return nil
}

// commonNames returns the common names of the certificates on the router.
func (c *importTestClient) commonNames() string {
	var names []string
	for _, certificate := range c.certificates {
		names = append(names, certificate.row["common-name"])
	}
	return strings.Join(names, ", ")
}

func (c *importTestClient) checkNoFiles(t *testing.T) {
	t.Helper()
	if len(c.files) > 0 {
		t.Errorf("files stay on the router: %v", slices.Collect(maps.Keys(c.files)))
	}
}

func certificateImportConfig(attributes map[string]string) cty.Value {
	r := ResourceSystemCertificate()
	files := map[string]cty.Value{}
	for name, ty := range r.CoreConfigSchema().ImpliedType().AttributeType("import").ElementType().AttributeTypes() {
		files[name] = cty.NullVal(ty)
		if value, ok := attributes[name]; ok {
			files[name] = cty.StringVal(value)
		}
	}
	return rawConfigFor(r, map[string]cty.Value{
		"name": cty.StringVal("external.crt"), "common_name": cty.StringVal("External Certificate"),
		"import": cty.SetVal([]cty.Value{cty.ObjectVal(files)}),
	})
}

func certificateContentConfig(cert, key, passphrase string) cty.Value {
	return certificateImportConfig(map[string]string{"cert_file_content": cert, "key_file_content": key, "passphrase": passphrase})
}

func TestSystemCertificateImportWaitsForNewFiles(t *testing.T) {
	setTestRouterOSVersion(t, "7.16.2")

	for _, tc := range []struct {
		desc      string
		client    *importTestClient
		fileReads int
	}{
		{"API", &importTestClient{transport: TransportAPI}, 2},
		{"API with an empty reply", &importTestClient{transport: TransportAPI, emptyReply: true}, 2},
		{"REST with an empty reply", &importTestClient{transport: TransportREST, emptyReply: true}, 2},
		{"API with a slow file list", &importTestClient{transport: TransportAPI, lateReads: 2}, 6},
		{"REST does not need a read", &importTestClient{transport: TransportREST}, 0},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			createCertificate(t, tc.client, certificateContentConfig(
				testSystemCertificatesImportCert, testSystemCertificatesImportKey, "11111111"))

			if tc.client.certificates[0].row["private-key"] != "true" {
				t.Error("the key is not imported")
			}
			if tc.client.fileReads != tc.fileReads {
				t.Errorf("the provider read /file %d times, want %d", tc.client.fileReads, tc.fileReads)
			}
			tc.client.checkNoFiles(t)
		})
	}
}

// The provider does not know the size of these files, but RouterOS must list them before the import.
func TestSystemCertificateImportListsFilesOfTheUser(t *testing.T) {
	setTestRouterOSVersion(t, "7.16.2")

	for _, transport := range []TransportType{TransportAPI, TransportREST} {
		t.Run(fmt.Sprint(transport), func(t *testing.T) {
			client := &importTestClient{transport: transport, files: map[string]*newFile{
				"external.crt": {contents: testSystemCertificatesImportCert}, "external.key": {contents: testSystemCertificatesImportKey},
			}}
			createCertificate(t, client, certificateImportConfig(map[string]string{
				"cert_file_name": "external.crt", "key_file_name": "external.key", "passphrase": "11111111",
			}))

			if client.certificates[0].row["private-key"] != "true" {
				t.Error("the key is not imported")
			}
		})
	}
}

func TestSystemCertificateImportReportsFailures(t *testing.T) {
	setTestRouterOSVersion(t, "7.16.2")
	const cert, key = testSystemCertificatesImportCert, testSystemCertificatesImportKey

	for _, tc := range []struct {
		desc       string
		existing   string // name of the certificate on the router before the import
		attributes map[string]string
		wantError  string
		wantId     string // a certificate that the import added must be in the state, so that Terraform can delete it
	}{
		{"no certificate in the file", "", map[string]string{"cert_file_content": "nothing", "key_file_content": key, "passphrase": "11111111"},
			`did not import a certificate with the name "external.crt"`, ""},
		{"certificate is on the router with another name", "other.crt", map[string]string{"cert_file_content": cert},
			`did not import a certificate with the name "external.crt"`, ""},
		{"wrong passphrase", "", map[string]string{"cert_file_content": cert, "key_file_content": key, "passphrase": "wrong"},
			`did not import the private key of the certificate "external.crt"`, "*1"},
		// Terraform deletes a certificate that is in the state after a failed create.
		{"wrong passphrase, certificate was on the router before", "external.crt",
			map[string]string{"cert_file_content": cert, "key_file_content": key, "passphrase": "wrong"},
			`did not import the private key of the certificate "external.crt"`, ""},
		{"no key in the file", "", map[string]string{"cert_file_content": cert, "key_file_content": "nothing"},
			`did not import the private key of the certificate "external.crt"`, "*1"},
		{"key file is missing", "", map[string]string{"cert_file_content": cert, "key_file_name": "missing.key"},
			"input does not match any value of file-name", "*1"},
	} {
		for _, transport := range []TransportType{TransportAPI, TransportREST} {
			t.Run(fmt.Sprintf("%s/%v", tc.desc, transport), func(t *testing.T) {
				client := &importTestClient{transport: transport}
				if tc.existing != "" {
					client.addCertificate(tc.existing, cert)
				}
				id, applyError := applyCertificate(t, client, certificateImportConfig(tc.attributes))

				if !strings.Contains(applyError, tc.wantError) {
					t.Errorf("the create reports %q, want %q", applyError, tc.wantError)
				}
				if id != tc.wantId {
					t.Errorf("the state has the certificate %q, want %q", id, tc.wantId)
				}
				client.checkNoFiles(t)
			})
		}
	}
}

// RouterOS allows several certificates with the same name.
func TestSystemCertificateImportFindsItsCertificate(t *testing.T) {
	setTestRouterOSVersion(t, "7.16.2")

	const (
		cert         = testSystemCertificatesImportCert
		intermediate = "-----BEGIN CERTIFICATE-----\nintermediate\n-----END CERTIFICATE-----\n"
	)

	for _, tc := range []struct{ desc, existing, contents, wantId string }{
		{"another certificate has the name", intermediate, cert, "*2"},
		{"the certificate is on the router", cert, cert, "*1"},
		{"chain", "", cert + intermediate, "*1"},
		{"chain with an intermediate that is on the router", intermediate, cert + intermediate, "*2"},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			client := &importTestClient{transport: TransportAPI}
			if tc.existing != "" {
				client.addCertificate("external.crt", tc.existing)
			}
			id, applyError := applyCertificate(t, client, certificateContentConfig(
				tc.contents, testSystemCertificatesImportKey, "11111111"))

			if id != tc.wantId || applyError != "" {
				t.Errorf("the state has the certificate %q, want %q, error %q", id, tc.wantId, applyError)
			}
		})
	}
}

func TestFileCreateFailures(t *testing.T) {
	const never = 1 << 30

	for _, tc := range []struct {
		desc                  string
		client                *importTestClient
		contents              string
		timeout               time.Duration
		wantError             string
		minimumWait, longWait time.Duration
	}{
		{"RouterOS never lists the file", &importTestClient{lateReads: never}, "contents", time.Hour,
			`did not list the new file "new" with its size of 8 bytes`, 5 * time.Second, time.Minute},
		{"Terraform stops", &importTestClient{lateReads: never}, "contents", time.Second,
			`did not list the new file "new" with its size of 8 bytes`, time.Second, time.Second},
		{"RouterOS rejects the size", &importTestClient{sizeLimit: 4095, lateReads: 10}, strings.Repeat("x", 4096), time.Hour,
			"with 4096 bytes: from RouterOS device: data too long", 0, 5 * time.Second},
		{"RouterOS closes the connection", &importTestClient{}, strings.Repeat("x", 1<<16), time.Hour,
			"65536 bytes", 0, 0},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tc.client.transport = TransportAPI
				ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
				defer cancel()
				start := time.Now()
				_, diags := fileCreate(ctx, "new", tc.contents, tc.client)

				if !diags.HasError() {
					t.Fatal("the file is reported as created")
				}
				if text := diags[0].Summary; !strings.Contains(text, tc.wantError) {
					t.Errorf("the error is %q, want %q", text, tc.wantError)
				}
				if waited := time.Since(start); waited < tc.minimumWait || waited > tc.longWait {
					t.Errorf("the provider waited %v, want %v to %v", waited, tc.minimumWait, tc.longWait)
				}
				tc.client.checkNoFiles(t)
			})
		})
	}
}

var reImportFile = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// testCheckNoImportFiles fails when a file that the provider created for an import is still on the router.
func testCheckNoImportFiles(*terraform.State) error {
	files, err := ReadItems(nil, "/file", testAccProvider.Meta().(Client))
	if err != nil {
		return err
	}
	for _, file := range *files {
		if reImportFile.MatchString(file["name"]) {
			return fmt.Errorf("the file %v stays on the router", file["name"])
		}
	}
	return nil
}

func testCheckNoImportedCertificate(*terraform.State) error {
	certificates, err := ReadItems(nil, "/certificate", testAccProvider.Meta().(Client))
	if err != nil {
		return err
	}
	for _, certificate := range *certificates {
		switch certificate["common-name"] {
		case "External Certificate", "Intermediate Certificate":
			return fmt.Errorf("the certificate %v stays on the router", certificate["name"])
		}
	}
	return nil
}

const testSystemCertificatesIntermediateCert = `-----BEGIN CERTIFICATE-----
MIIBfDCCASKgAwIBAgIUWTEt7rkDDk0iDcJC4P4pUvQRB8cwCgYIKoZIzj0EAwIw
IzEhMB8GA1UEAwwYSW50ZXJtZWRpYXRlIENlcnRpZmljYXRlMCAXDTI2MTIyOTIw
MDY1MFoYDzIxMjYxMjA1MjAwNjUwWjAjMSEwHwYDVQQDDBhJbnRlcm1lZGlhdGUg
Q2VydGlmaWNhdGUwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAQ12L6j5NkwveIJ
MSqOzDRrbX4Bp+5kceXQn7tmjac7Jm3ZuKCz5l+2e6sFjJGJGxndumHhroXb1eXC
L6wVT37AozIwMDAdBgNVHQ4EFgQUgyabROWaJNrvlPs1+chg/jyA48MwDwYDVR0T
AQH/BAUwAwEB/zAKBggqhkjOPQQDAgNIADBFAiEA4dKLUM0wTF8vhbfrqPXLP1S9
N0jzA2Aq2z/OzXDtqXkCICN2BaSwrM9IhR5dd1p1h6Y3U6EzGX+QUkP08LhyLlvt
-----END CERTIFICATE-----
`

func TestAccSystemCertificatesTest_importContent(t *testing.T) {
	const (
		cert       = "cert_file_content = <<EOT\n" + testSystemCertificatesImportCert + "EOT\n"
		chain      = "cert_file_content = <<EOT\n" + testSystemCertificatesImportCert + testSystemCertificatesIntermediateCert + "EOT\n"
		key        = "key_file_content = <<EOT\n" + testSystemCertificatesImportKey + "EOT\n"
		passphrase = "passphrase = \"11111111\"\n"
		sameName   = `
resource "routeros_system_certificate" "same_name" {
	name        = "external.crt"
	common_name = "Another Certificate"
	sign {}
}
`
	)

	for _, tc := range []struct{ desc, files, before, privateKey, wantError string }{
		{"certificate and key", cert + key + passphrase, "", "true", ""},
		{"certificate", cert, "", "false", ""},
		{"key of a certificate file", "cert_file_name = \"external.crt\"\n" + key + passphrase, "", "true", ""},
		{"chain and key", chain + key + passphrase, "", "true", ""},
		{"name in use", cert + key + passphrase, sameName, "true", ""},
		{"no certificate", "cert_file_content = \"nothing\"\n" + key + passphrase, "", "", "did not import a certificate"},
		{"wrong passphrase", cert + key + "passphrase = \"wrong\"\n", "", "", "did not import the private key"},
		// RouterOS 7.12 rejects a file of this size.
		{"5000 bytes", "cert_file_content = format(\"%05000d\", 0)\n", "", "", "data too long|did not import a certificate"},
		{"70000 bytes", "cert_file_content = format(\"%070000d\", 0)\n", "", "", "70000 bytes"},
	} {
		for _, name := range testNames {
			t.Run(tc.desc+"/"+name, func(t *testing.T) {
				dependsOn := ""
				if tc.before != "" {
					dependsOn = "depends_on = [routeros_system_certificate.same_name]"
				}
				step := resource.TestStep{
					PreConfig: func() {
						if strings.Contains(tc.files, "cert_file_name") {
							testSystemCertificatesUploadFiles(t)
						}
					},
					Config: providerConfig + tc.before + `
resource "routeros_system_certificate" "external" {
	name        = "external.crt"
	common_name = "External Certificate"
	import {
` + tc.files + `
	}
	` + dependsOn + `
}
`,
				}
				if tc.wantError != "" {
					step.ExpectError = regexp.MustCompile(strings.ReplaceAll(tc.wantError, " ", `\s+`))
				} else {
					step.Check = resource.ComposeTestCheckFunc(
						testResourcePrimaryInstanceId(testSystemCertificatesImportAddress),
						resource.TestCheckResourceAttr(testSystemCertificatesImportAddress, "common_name", "External Certificate"),
						resource.TestCheckResourceAttr(testSystemCertificatesImportAddress, "private_key", tc.privateKey),
						testCheckNoImportFiles,
					)
				}

				resource.Test(t, resource.TestCase{
					PreCheck: func() {
						testAccPreCheck(t)
						testSetTransportEnv(t, name)
					},
					ProviderFactories: testAccProviderFactories,
					CheckDestroy:      resource.ComposeTestCheckFunc(testCheckNoImportedCertificate, testCheckNoImportFiles),
					Steps:             []resource.TestStep{step},
				})
			})
		}
	}
}
