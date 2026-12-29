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

// newFileTestClient treats a new file as RouterOS does. It lists the file at a later read of /file, and an import before
// that fails for a certificate, but reports success for a key. The reply of REST to the creation is the listed file.
type newFileTestClient struct {
	transport TransportType
	// emptyReply is the reply to the creation from RouterOS 7.12, over the API and REST.
	emptyReply bool
	// lateReads is the number of reads of /file that do not show the file with its full size.
	lateReads int

	files     map[string]*newFile
	fileReads int
	cert      MikrotikItem
}

func (c *newFileTestClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }
func (c *newFileTestClient) GetTransport() TransportType  { return c.transport }

func (c *newFileTestClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	switch {
	case method == crudCreate && url.Path == "/file":
		maps.Copy(*result.(*MikrotikItem), c.createFile(item["name"], item["contents"]))
	case method == crudRead && url.Path == "/file":
		*result.(*[]MikrotikItem) = c.readFiles(strings.Join(url.Query, " "))
	case method == crudRemove && strings.HasPrefix(url.Path, "/file"):
		name := strings.TrimPrefix(item[".id"]+strings.Join(url.Query, ""), "=.id=")
		if _, ok := c.files[strings.TrimPrefix(name, "*")]; !ok {
			return errors.New("no such item")
		}
		delete(c.files, strings.TrimPrefix(name, "*"))
	case method == crudImport:
		return c.importFile(item)
	case method == crudRead && url.Path == "/certificate":
		if c.cert != nil {
			*result.(*[]MikrotikItem) = []MikrotikItem{c.cert}
		}
	default:
		return fmt.Errorf("unexpected request %v %v", method, url)
	}
	return nil
}

func (c *newFileTestClient) createFile(name, contents string) MikrotikItem {
	if c.files == nil {
		c.files = map[string]*newFile{}
	}
	file := &newFile{contents: contents}
	c.files[name] = file
	switch {
	case c.emptyReply:
		return nil
	case c.transport == TransportREST:
		file.listed = true
		return MikrotikItem{".id": "*" + name, "name": name, "size": fmt.Sprint(len(contents))}
	default:
		return MikrotikItem{"ret": "*" + name}
	}
}

func (c *newFileTestClient) readFiles(query string) []MikrotikItem {
	c.fileReads++
	var rows []MikrotikItem
	for name, file := range c.files {
		if !strings.Contains(query, "name="+name) {
			continue
		}
		file.reads++
		switch {
		case file.reads > c.lateReads:
			file.listed = true
			rows = append(rows, MikrotikItem{".id": "*" + name, "name": name, "size": fmt.Sprint(len(file.contents))})
		case file.reads == c.lateReads:
			rows = append(rows, MikrotikItem{".id": "*" + name, "name": name, "size": "0"})
		}
	}
	return rows
}

func (c *newFileTestClient) importFile(item MikrotikItem) error {
	file := c.files[item["file-name"]]
	isKey := strings.Contains(file.contents, "PRIVATE KEY")
	switch {
	case !file.listed && !isKey:
		return errors.New("from RouterOS device: input does not match any value of file-name")
	case file.listed && isKey && item["passphrase"] == "11111111" && c.cert != nil:
		c.cert["private-key"] = "true"
		delete(c.files, item["file-name"])
	case file.listed && strings.Contains(file.contents, "BEGIN CERTIFICATE"):
		c.cert = MikrotikItem{".id": "*1", "name": item["name"], "common-name": "External Certificate"}
	}
	return nil
}

func certificateContentConfig(cert, key, passphrase string) cty.Value {
	r := ResourceSystemCertificate()
	files := map[string]cty.Value{}
	for name, ty := range r.CoreConfigSchema().ImpliedType().AttributeType("import").ElementType().AttributeTypes() {
		files[name] = cty.NullVal(ty)
	}
	files["cert_file_content"], files["key_file_content"] = cty.StringVal(cert), cty.StringVal(key)
	files["passphrase"] = cty.StringVal(passphrase)
	return rawConfigFor(r, map[string]cty.Value{
		"name": cty.StringVal("external.crt"), "common_name": cty.StringVal("External Certificate"),
		"import": cty.SetVal([]cty.Value{cty.ObjectVal(files)}),
	})
}

func TestSystemCertificateImportWaitsForNewFiles(t *testing.T) {
	setTestRouterOSVersion(t, "7.16.2")

	for _, tc := range []struct {
		desc      string
		client    *newFileTestClient
		fileReads int
	}{
		{"API", &newFileTestClient{transport: TransportAPI}, 2},
		{"API with an empty reply", &newFileTestClient{transport: TransportAPI, emptyReply: true}, 2},
		{"REST with an empty reply", &newFileTestClient{transport: TransportREST, emptyReply: true}, 2},
		{"API with a slow file list", &newFileTestClient{transport: TransportAPI, lateReads: 2}, 6},
		{"REST does not need a read", &newFileTestClient{transport: TransportREST}, 0},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			createCertificate(t, tc.client, certificateContentConfig(
				testSystemCertificatesImportCert, testSystemCertificatesImportKey, "11111111"))

			if tc.client.cert["private-key"] != "true" {
				t.Error("the key is not imported")
			}
			if len(tc.client.files) > 0 {
				t.Errorf("files stay on the router: %v", slices.Collect(maps.Keys(tc.client.files)))
			}
			if tc.client.fileReads != tc.fileReads {
				t.Errorf("the provider read /file %d times, want %d", tc.client.fileReads, tc.fileReads)
			}
		})
	}
}

func TestSystemCertificateImportLeavesNoFileAfterAFailure(t *testing.T) {
	setTestRouterOSVersion(t, "7.16.2")

	for _, tc := range []struct{ desc, cert, passphrase, wantError string }{
		{"no certificate in the file", "nothing", "11111111", "resource not found: name=external.crt"},
		{"wrong passphrase", testSystemCertificatesImportCert, "wrong", ""},
	} {
		for _, transport := range []TransportType{TransportAPI, TransportREST} {
			t.Run(fmt.Sprintf("%s/%v", tc.desc, transport), func(t *testing.T) {
				client := &newFileTestClient{transport: transport}
				diags := applyCertificate(t, client, certificateContentConfig(tc.cert, testSystemCertificatesImportKey, tc.passphrase))

				var got string
				for _, d := range diags {
					got += d.Summary
				}
				if !strings.Contains(got, tc.wantError) {
					t.Errorf("the create reports %q, want %q", got, tc.wantError)
				}
				if len(client.files) > 0 {
					t.Errorf("files stay on the router: %v", slices.Collect(maps.Keys(client.files)))
				}
			})
		}
	}
}

func TestFileCreateStopsWaiting(t *testing.T) {
	t.Run("at the limit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			client := &newFileTestClient{transport: TransportAPI, lateReads: 1 << 30}
			start := time.Now()
			_, diags := fileCreate(context.Background(), "new", "contents", client)

			if !diags.HasError() {
				t.Fatal("a file that RouterOS never lists is reported as created")
			}
			if text := diags[0].Summary; !strings.Contains(text, `"new"`) || !strings.Contains(text, "8 bytes") {
				t.Errorf("the error %q does not name the file and its size", text)
			}
			if waited := time.Since(start); waited < 5*time.Second || waited > time.Minute {
				t.Errorf("the provider waited %v, want between 5s and 1m", waited)
			}
			if len(client.files) > 0 {
				t.Error("the file stays on the router")
			}
		})
	})

	t.Run("when Terraform stops", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			start := time.Now()
			_, diags := fileCreate(ctx, "new", "contents", &newFileTestClient{transport: TransportAPI, lateReads: 1 << 30})

			if !diags.HasError() {
				t.Fatal("a file that RouterOS never lists is reported as created")
			}
			if waited := time.Since(start); waited != time.Second {
				t.Errorf("the provider waited %v, want 1s", waited)
			}
		})
	})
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

func TestAccSystemCertificatesTest_importContent(t *testing.T) {
	const (
		cert = "cert_file_content = <<EOT\n" + testSystemCertificatesImportCert + "EOT\n"
		key  = "key_file_content = <<EOT\n" + testSystemCertificatesImportKey + "EOT\npassphrase = \"11111111\"\n"
	)

	for _, tc := range []struct{ desc, files, privateKey, wantError string }{
		{"certificate and key", cert + key, "true", ""},
		{"certificate", cert, "false", ""},
		// RouterOS can report a successful import of a key that it did not import.
		{"key of a certificate file", "cert_file_name = \"external.crt\"\n" + key, "true", ""},
		{"no certificate", "cert_file_content = \"nothing\"\n" + key, "", "resource not found: name=external.crt"},
	} {
		for _, name := range testNames {
			t.Run(tc.desc+"/"+name, func(t *testing.T) {
				step := resource.TestStep{
					PreConfig: func() {
						if strings.Contains(tc.files, "cert_file_name") {
							testSystemCertificatesUploadFiles(t)
						}
					},
					Config: providerConfig + `
resource "routeros_system_certificate" "external" {
	name        = "external.crt"
	common_name = "External Certificate"
	import {
` + tc.files + `
	}
}
`,
				}
				if tc.wantError != "" {
					step.ExpectError = regexp.MustCompile(tc.wantError)
				} else {
					step.Check = resource.ComposeTestCheckFunc(
						testResourcePrimaryInstanceId(testSystemCertificatesImportAddress),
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
					CheckDestroy: resource.ComposeTestCheckFunc(
						testCheckResourceDestroy("/certificate", "routeros_system_certificate"),
						testCheckNoImportFiles,
					),
					Steps: []resource.TestStep{step},
				})
			})
		}
	}
}
