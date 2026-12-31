package routeros

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The chain of testSystemCertificatesImportCert on the router of importTestClient.
const (
	testChainIntermediate = "-----BEGIN CERTIFICATE-----\ncommon-name=Intermediate skid=intermediate akid=root issuer=CN=Root\n-----END CERTIFICATE-----\n"
	testChainRoot         = "-----BEGIN CERTIFICATE-----\ncommon-name=Root skid=root akid= issuer=CN=Root\n-----END CERTIFICATE-----\n"
	testChainUnrelated    = "-----BEGIN CERTIFICATE-----\ncommon-name=Unrelated skid=unrelated akid= issuer=CN=Unrelated\n-----END CERTIFICATE-----\n"
	testChainSecondLeaf   = "-----BEGIN CERTIFICATE-----\ncommon-name=Second akid=intermediate issuer=CN=Intermediate\n-----END CERTIFICATE-----\n"
	testChain             = testSystemCertificatesImportCert + testChainIntermediate + testChainRoot
)

func chainIds(state cty.Value) string {
	if state.IsNull() || state.GetAttr("chain_ids").IsNull() {
		return ""
	}
	var ids []string
	for _, id := range state.GetAttr("chain_ids").AsValueSlice() {
		ids = append(ids, id.AsString())
	}
	return strings.Join(ids, ", ")
}

func TestSystemCertificateDeletesItsChain(t *testing.T) {
	type certificate struct{ name, contents string }

	for _, tc := range []struct {
		desc     string
		before   []certificate // on the router before the import
		contents string
		wantIds  string
		after    []certificate // added to the router after the import
		wantLeft string        // on the router after Terraform deletes the certificate
	}{
		{"chain", nil, testChain, "*2, *3", nil, ""},
		{"no chain", nil, testSystemCertificatesImportCert, "", nil, ""},
		{"unrelated certificate in the file", nil, testSystemCertificatesImportCert + testChainUnrelated, "*2", nil, ""},
		{"chain was on the router before", []certificate{{"ca", testChainIntermediate}, {"root", testChainRoot}}, testChain, "", nil,
			"Intermediate, Root"},
		{"intermediate was on the router before", []certificate{{"ca", testChainIntermediate}}, testChain, "*3", nil, "Intermediate, Root"},
		{"root was on the router before", []certificate{{"external.crt", testChainRoot}}, testChain, "*3", nil, "Root"},
		{"certificate was on the router before", []certificate{{"external.crt", testSystemCertificatesImportCert}}, testChain, "*2, *3", nil, ""},
		{"another certificate uses the chain", nil, testChain, "*2, *3", []certificate{{"second", testChainSecondLeaf}},
			"Intermediate, Root, Second"},
		{"another certificate has a similar name", []certificate{{"external.crt_1", testChainUnrelated}}, testChain, "*3, *4", nil, "Unrelated"},
		{"router has the private key of the issuer", []certificate{{"ca", "-----BEGIN CERTIFICATE-----\n" +
			"common-name=Intermediate skid=intermediate akid=root issuer=CN=Root private-key=true\n-----END CERTIFICATE-----\n"}},
			testSystemCertificatesImportCert, "", nil, "Intermediate"},
		{"file has the private key of the root", nil, testSystemCertificatesImportCert + "-----BEGIN CERTIFICATE-----\n" +
			"common-name=Root skid=root akid= issuer=CN=Root private-key=true\n-----END CERTIFICATE-----\n" + testChainIntermediate,
			"*2, *3", nil, ""},
	} {
		for _, version := range []string{"7.18.2", "7.19.6", "7.21.5"} {
			for _, transport := range []TransportType{TransportAPI, TransportREST} {
				t.Run(fmt.Sprintf("%s/%s/%v", tc.desc, version, transport), func(t *testing.T) {
					setTestRouterOSVersion(t, version)
					client := &importTestClient{transport: transport}
					for _, c := range tc.before {
						client.addCertificate(c.name, c.contents)
					}
					config := certificateContentConfig(tc.contents, testSystemCertificatesImportKey, "11111111")
					state, messages := changeCertificate(t, client, cty.NullVal(config.Type()), config)
					if messages != "" {
						t.Fatalf("create: %v", messages)
					}
					if ids := chainIds(state); ids != tc.wantIds {
						t.Errorf("chain_ids is %q, want %q", ids, tc.wantIds)
					}

					for _, c := range tc.after {
						client.addCertificate(c.name, c.contents)
					}
					if _, messages := changeCertificate(t, client, state, cty.NullVal(config.Type())); messages != "" {
						t.Fatalf("delete: %v", messages)
					}
					if left := client.commonNames(); left != tc.wantLeft {
						t.Errorf("the router has the certificates %q, want %q", left, tc.wantLeft)
					}
				})
			}
		}
	}
}

func TestSystemCertificateDeleteWithoutItsWholeChain(t *testing.T) {
	setTestRouterOSVersion(t, "7.25.3")
	config := certificateContentConfig(testChain, "", "")

	for _, tc := range []struct {
		desc      string
		change    func(client *importTestClient)
		wantError string
		wantLeft  string
	}{
		{"intermediate deleted outside of Terraform", func(client *importTestClient) {
			if err := client.changeCertificate(crudRemove, "*2", nil); err != nil {
				t.Fatal(err)
			}
		}, "", ""},
		{"RouterOS does not delete the intermediate", func(client *importTestClient) { client.undeletable = "*2" },
			`cannot delete the certificate "external.crt" with the ID *2`, "Intermediate"},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			client := &importTestClient{transport: TransportAPI}
			state, messages := changeCertificate(t, client, cty.NullVal(config.Type()), config)
			if messages != "" {
				t.Fatalf("create: %v", messages)
			}
			tc.change(client)
			_, messages = changeCertificate(t, client, state, cty.NullVal(config.Type()))

			if !strings.Contains(messages, tc.wantError) || (tc.wantError == "" && messages != "") {
				t.Errorf("the delete reports %q, want %q", messages, tc.wantError)
			}
			if left := client.commonNames(); left != tc.wantLeft {
				t.Errorf("the router has the certificates %q, want %q", left, tc.wantLeft)
			}
		})
	}
}

// A certificate can have no key identifiers. Then the provider compares the names.
func TestSystemCertificateKeepsIssuerInUseWithoutKeyIdentifiers(t *testing.T) {
	const begin, end = "-----BEGIN CERTIFICATE-----\n", "\n-----END CERTIFICATE-----\n"

	for _, tc := range []struct{ desc, issuer, other, wantLeft string }{
		{"no authority key identifier", "common-name=CA skid=ca issuer=CN=Root", "common-name=Other akid= issuer=C=US,CN=CA", "CA, Other"},
		{"no subject key identifier", "common-name=CA skid= issuer=CN=Root", "common-name=Other akid=ca issuer=C=US,CN=CA", "CA, Other"},
		{"issuer without a common name", "skid=ca issuer=O=CA", "common-name=Other akid= issuer=O=CA", ", Other"},
		{"another issuer", "common-name=CA skid=ca issuer=CN=Root", "common-name=Other akid= issuer=CN=Another", "Other"},
		{"another issuer with the same name", "common-name=CA skid=ca issuer=CN=Root", "common-name=Other akid=another issuer=CN=CA", "Other"},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			setTestRouterOSVersion(t, "7.25.3")
			client := &importTestClient{transport: TransportAPI}
			config := certificateContentConfig(testSystemCertificatesImportCert+begin+tc.issuer+end, "", "")
			state, messages := changeCertificate(t, client, cty.NullVal(config.Type()), config)
			if messages != "" {
				t.Fatalf("create: %v", messages)
			}
			client.addCertificate("other", begin+tc.other+end)
			if _, messages := changeCertificate(t, client, state, cty.NullVal(config.Type())); messages != "" {
				t.Fatalf("delete: %v", messages)
			}
			if left := client.commonNames(); left != tc.wantLeft {
				t.Errorf("the router has the certificates %q, want %q", left, tc.wantLeft)
			}
		})
	}
}

// A failed import must not leave certificates that Terraform does not know.
func TestSystemCertificateFailedImportLeavesNoChain(t *testing.T) {
	const key = testSystemCertificatesImportKey

	for _, tc := range []struct {
		desc, existing        string // name of the certificate on the router before the import
		contents, passphrase  string
		wantError             string
		wantIds               string
		wantLeft, afterDelete string
	}{
		{"certificate has another name", "other.crt", testChain, "11111111", `did not import a certificate with the name "external.crt"`,
			"", "External Certificate", ""},
		{"wrong passphrase, certificate was on the router before", "external.crt", testChain, "wrong", "did not import the private key",
			"", "External Certificate", ""},
		{"wrong passphrase", "", testChain, "wrong", "did not import the private key",
			"*2, *3", "External Certificate, Intermediate, Root", ""},
		{"file without the certificate", "", testChainIntermediate + testChainRoot, "11111111",
			`did not import a certificate with the name "external.crt"`, "", "", ""},
	} {
		for _, version := range []string{"7.18.2", "7.19.6"} {
			t.Run(tc.desc+"/"+version, func(t *testing.T) {
				setTestRouterOSVersion(t, version)
				client := &importTestClient{transport: TransportAPI}
				if tc.existing != "" {
					client.addCertificate(tc.existing, testSystemCertificatesImportCert)
				}
				config := certificateContentConfig(tc.contents, key, tc.passphrase)
				state, messages := changeCertificate(t, client, cty.NullVal(config.Type()), config)

				if !strings.Contains(messages, tc.wantError) {
					t.Errorf("the create reports %q, want %q", messages, tc.wantError)
				}
				if ids := chainIds(state); ids != tc.wantIds {
					t.Errorf("chain_ids is %q, want %q", ids, tc.wantIds)
				}
				if left := client.commonNames(); left != tc.wantLeft {
					t.Errorf("the router has the certificates %q, want %q", left, tc.wantLeft)
				}
				if tc.wantIds == "" {
					return
				}
				if _, messages := changeCertificate(t, client, state, cty.NullVal(config.Type())); messages != "" {
					t.Fatalf("delete: %v", messages)
				}
				if left := client.commonNames(); left != tc.afterDelete {
					t.Errorf("after the delete, the router has the certificates %q, want %q", left, tc.afterDelete)
				}
			})
		}
	}
}

// parallelTestClient adds a certificate during an import, if the provider sends both requests at the same time.
type parallelTestClient struct {
	*importTestClient
	mutex              sync.Mutex
	importing, created chan struct{}
}

func (c *parallelTestClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	if method == crudImport {
		close(c.importing)
		select {
		case <-c.created:
		case <-time.After(200 * time.Millisecond):
		}
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if method == crudCreate && url.Path == "/certificate" {
		defer close(c.created)
		c.addCertificate(item["name"], "common-name="+item["common-name"])
		*result.(*MikrotikItem) = maps.Clone(c.certificates[len(c.certificates)-1].row)
		return nil
	}
	return c.importTestClient.SendRequest(method, url, item, result)
}

// RouterOS before 7.19 gives an intermediate certificate a name that another resource can also use.
func TestSystemCertificateChainHasNoCertificateOfAnotherResource(t *testing.T) {
	setTestRouterOSVersion(t, "7.18.2")
	client := &parallelTestClient{
		importTestClient: &importTestClient{transport: TransportREST}, importing: make(chan struct{}), created: make(chan struct{}),
	}

	t.Run("import", func(t *testing.T) {
		t.Parallel()
		config := certificateContentConfig(testSystemCertificatesImportCert, "", "")
		state, messages := changeCertificate(t, client, cty.NullVal(config.Type()), config)
		if ids := chainIds(state); ids != "" || messages != "" {
			t.Errorf("chain_ids is %q, want no ID, messages %q", ids, messages)
		}
	})
	t.Run("another resource", func(t *testing.T) {
		t.Parallel()
		<-client.importing
		createCertificate(t, client, rawConfigFor(ResourceSystemCertificate(), map[string]cty.Value{
			"name": cty.StringVal("external.crt_1"), "common_name": cty.StringVal("Another"),
		}))
	})
}

// Before RouterOS 7.15, the import cannot change trusted, so the provider changes it after the import.
func TestSystemCertificateImportAppliesTrustedToTheChain(t *testing.T) {
	setTestRouterOSVersion(t, "7.14.3")

	for _, transport := range []TransportType{TransportAPI, TransportREST} {
		t.Run(fmt.Sprint(transport), func(t *testing.T) {
			client := &importTestClient{transport: transport}
			attributes := certificateContentConfig(testChain, "", "").AsValueMap()
			attributes["trusted"] = cty.False
			createCertificate(t, client, cty.ObjectVal(attributes))

			for _, certificate := range client.certificates {
				if certificate.row["trusted"] != "false" {
					t.Errorf("the router trusts the certificate %q", certificate.row["common-name"])
				}
			}
		})
	}
}

const testChainNamePrefix = "Chain Test "

type testCertificate struct {
	certificate *x509.Certificate
	key         *ecdsa.PrivateKey
	pem, keyPem string
}

// testIssueCertificate creates a certificate for a test. Without an issuer, the certificate is a root certificate.
func testIssueCertificate(t *testing.T, name string, issuer *testCertificate, isCA bool) *testCertificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serialNumber, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: serialNumber, Subject: pkix.Name{CommonName: testChainNamePrefix + name},
		NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: isCA, BasicConstraintsValid: true,
	}
	parent, parentKey := template, key
	if issuer != nil {
		parent, parentKey = issuer.certificate, issuer.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDer, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return &testCertificate{certificate, key,
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDer}))}
}

// testCheckChainCertificates compares the certificates of the chain tests on the router with the wanted common names.
func testCheckChainCertificates(want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		certificates, err := ReadItems(nil, "/certificate", testAccProvider.Meta().(Client))
		if err != nil {
			return err
		}
		var got []string
		for _, certificate := range *certificates {
			if name, ok := strings.CutPrefix(certificate["common-name"], testChainNamePrefix); ok {
				got = append(got, name)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			return fmt.Errorf("the router has the certificates %q, want %q", got, want)
		}
		return nil
	}
}

func testDeleteChainCertificates(*terraform.State) error {
	client := testAccProvider.Meta().(Client)
	certificates, err := ReadItems(nil, "/certificate", client)
	if err != nil {
		return err
	}
	for _, certificate := range *certificates {
		if strings.HasPrefix(certificate["common-name"], testChainNamePrefix) {
			if err := DeleteItem(&ItemId{Id, certificate.GetID(Id)}, "/certificate", client); err != nil {
				return err
			}
		}
	}
	return nil
}

func TestAccSystemCertificatesTest_importChain(t *testing.T) {
	const web, api = "routeros_system_certificate.web", "routeros_system_certificate.api"

	root := testIssueCertificate(t, "Root", nil, true)
	intermediate := testIssueCertificate(t, "Intermediate", root, true)
	first := testIssueCertificate(t, "Web", intermediate, false)
	renewed := testIssueCertificate(t, "Web", intermediate, false)
	other := testIssueCertificate(t, "API", intermediate, false)
	chain := intermediate.pem + root.pem

	config := func(address, commonName, contents, key, arguments string) string {
		label := strings.TrimPrefix(address, "routeros_system_certificate.")
		return fmt.Sprintf(`
resource "routeros_system_certificate" %q {
	name        = "chain-test-%s"
	common_name = %q
	import {
		cert_file_content = %q
		key_file_content  = %q
	}
	%s
}
`, label, label, testChainNamePrefix+commonName, contents, key, arguments)
	}
	const createFirst = "lifecycle {\n create_before_destroy = true\n }"
	step := func(config string, checks ...resource.TestCheckFunc) resource.TestStep {
		return resource.TestStep{Config: providerConfig + config, Check: resource.ComposeTestCheckFunc(checks...)}
	}
	chainLength := func(address, length string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr(address, "chain_ids.#", length)
	}

	for _, tc := range []struct {
		desc  string
		steps []resource.TestStep
		left  []string // on the router after Terraform deletes all certificates
	}{
		{"renewal", []resource.TestStep{
			step(config(web, "Web", first.pem+chain, first.keyPem, ""),
				chainLength(web, "2"), testCheckChainCertificates("Intermediate", "Root", "Web")),
			step(config(web, "Web", renewed.pem+chain, renewed.keyPem, ""),
				chainLength(web, "2"), testCheckChainCertificates("Intermediate", "Root", "Web")),
			step(config(web, "Web", renewed.pem+chain, renewed.keyPem, "trusted = false"),
				chainLength(web, "2"), testCheckChainCertificates("Intermediate", "Root", "Web")),
			step(config(web, "Web", renewed.pem, renewed.keyPem, ""),
				chainLength(web, "0"), testCheckChainCertificates("Web")),
		}, nil},
		// The new certificate uses the chain that the old one added, so the chain stays when Terraform deletes the old one.
		{"renewal with create_before_destroy", []resource.TestStep{
			step(config(web, "Web", first.pem+chain, first.keyPem, createFirst), chainLength(web, "2")),
			step(config(web, "Web", renewed.pem+chain, renewed.keyPem, createFirst),
				chainLength(web, "0"), testCheckChainCertificates("Intermediate", "Root", "Web")),
		}, []string{"Intermediate", "Root"}},
		{"two certificates with the same chain", []resource.TestStep{
			step(config(web, "Web", first.pem+chain, first.keyPem, "")),
			step(config(web, "Web", first.pem+chain, first.keyPem, "")+
				config(api, "API", other.pem+chain, other.keyPem, "depends_on = ["+web+"]"),
				chainLength(web, "2"), chainLength(api, "0"), testCheckChainCertificates("API", "Intermediate", "Root", "Web")),
		}, nil},
		{"chain with its own resource", []resource.TestStep{
			step(config(web, "Intermediate", chain, intermediate.keyPem, "")+
				config(api, "API", other.pem+chain, other.keyPem, "depends_on = ["+web+"]"),
				chainLength(web, "1"), chainLength(api, "0"), testCheckChainCertificates("API", "Intermediate", "Root")),
			step(config(web, "Intermediate", chain, intermediate.keyPem, ""), testCheckChainCertificates("Intermediate", "Root")),
		}, nil},
		{"certificate has another name", []resource.TestStep{
			step(config(web, "Web", first.pem, first.keyPem, "")),
			{
				Config: providerConfig + config(web, "Web", first.pem, first.keyPem, "") +
					config(api, "Web", first.pem+chain, first.keyPem, ""),
				ExpectError: regexp.MustCompile(`did\s+not\s+import\s+a\s+certificate\s+with\s+the\s+name\s+"chain-test-api"`),
			},
			step(config(web, "Web", first.pem, first.keyPem, ""), testCheckChainCertificates("Web")),
		}, nil},
	} {
		for _, name := range testNames {
			t.Run(tc.desc+"/"+name, func(t *testing.T) {
				resource.Test(t, resource.TestCase{
					PreCheck: func() {
						testAccPreCheck(t)
						testSetTransportEnv(t, name)
					},
					ProviderFactories: testAccProviderFactories,
					CheckDestroy: resource.ComposeTestCheckFunc(
						testCheckChainCertificates(tc.left...), testDeleteChainCertificates, testCheckNoImportFiles),
					Steps: tc.steps,
				})
			})
		}
	}
}

// The attribute trusted applies to each certificate of the file.
func TestAccSystemCertificatesTest_importChainNotTrusted(t *testing.T) {
	root := testIssueCertificate(t, "Root", nil, true)
	certificate := testIssueCertificate(t, "Web", root, false)

	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckChainCertificates(),
				Steps: []resource.TestStep{{
					Config: providerConfig + fmt.Sprintf(`
resource "routeros_system_certificate" "web" {
	name        = "chain-test-web"
	common_name = %q
	trusted     = false
	import {
		cert_file_content = %q
	}
}
`, testChainNamePrefix+"Web", certificate.pem+root.pem),
					Check: func(*terraform.State) error {
						certificates, err := ReadItems(nil, "/certificate", testAccProvider.Meta().(Client))
						if err != nil {
							return err
						}
						for _, certificate := range *certificates {
							if strings.HasPrefix(certificate["common-name"], testChainNamePrefix) && certificate["trusted"] != "false" {
								return fmt.Errorf("the router trusts the certificate %q", certificate["common-name"])
							}
						}
						return nil
					},
				}},
			})
		})
	}
}
