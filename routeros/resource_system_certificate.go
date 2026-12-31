package routeros

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/hashicorp/go-uuid"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/customdiff"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

/*
  {
    ".id": "*1",
    "akid": "",
    "authority": "true",
    "common-name": "MyRouter",
    "crl": "false",
    "days-valid": "3650",
    "digest-algorithm": "sha256",
    "expires-after": "519w4d15h28m25s",
    "fingerprint": "ad9b324e93dee5135d2f6292480b78a5e00ae7ab44bf082b10cb1947993793c7",
    "invalid-after": "mar/10/2033 17:57:09",
    "invalid-before": "mar/13/2023 17:57:09",
    "key-size": "2048",
    "key-type": "rsa",
    "key-usage": "key-cert-sign,crl-sign",
    "name": "root-cert",
    "private-key": "true",
    "serial-number": "21B9F571B54195D3",
    "skid": "c90ec1a6d381b97bfa6b2c2c5c3ee81cf80ea729",
    "smart-card-key": "false",
    "subject-alt-name": "",
    "trusted": "true"
  }
*/

// https://help.mikrotik.com/docs/display/ROS/Certificates
// https://wiki.mikrotik.com/wiki/Manual:System/Certificates
func ResourceSystemCertificate() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/certificate"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("import", "sign", "sign_via_scep", "cert_file_content", "key_file_content", "chain_ids"),

		"authority": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"akid": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Authority Key Identifier.",
		},
		"ca": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"ca_crl_host": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"ca_fingerprint": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"chain_ids": {
			Type:     schema.TypeList,
			Computed: true,
			Elem:     &schema.Schema{Type: schema.TypeString},
			Description: "IDs of the other certificates that the import added from the same file, for example the " +
				"intermediate certificates. Terraform deletes them together with this certificate, but keeps the issuer " +
				"of any other certificate on the router.",
		},
		"challenge_password": {
			Type:        schema.TypeString,
			Computed:    true,
			Sensitive:   true,
			Description: "A challenge password for scep client.",
		},
		"common_name": {
			Type:             schema.TypeString,
			Required:         true,
			ForceNew:         true,
			Description:      "Common Name (e.g. server FQDN or YOUR name).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"copy_from": {
			Type:        schema.TypeString,
			Optional:    true,
			ForceNew:    true,
			Description: "",
		},
		"country": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "Country Name (2 letter code).",
			ValidateFunc:     validation.StringLenBetween(2, 2),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"crl": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"days_valid": {
			Type:             schema.TypeInt,
			Optional:         true,
			ForceNew:         true,
			Description:      "Certificate lifetime.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"dsa": {
			Type:     schema.TypeBool,
			Computed: true,
		},
		"digest_algorithm": {
			Type:     schema.TypeBool,
			Computed: true,
		},
		"expired": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Set to true if certificate is expired.",
		},
		"expires_after": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"fingerprint": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"import": {
			Type:          schema.TypeSet,
			Optional:      true,
			ForceNew:      true,
			ConflictsWith: []string{"sign", "sign_via_scep"},
			MaxItems:      1,
			Elem: &schema.Resource{
				Schema: map[string]*schema.Schema{
					"cert_file_content": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "Certificate in PEM format.",
					},
					"cert_file_name": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "Certificate file name that will be imported.",
					},
					"key_file_content": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "Key in PEM format.",
					},
					"key_file_name": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "Key file name that will be imported.",
					},
					"passphrase": {
						Type:        schema.TypeString,
						Optional:    true,
						Sensitive:   true,
						Description: "File passphrase if there is such.",
					},
				},
			},
		},
		"invalid_after": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The date after which certificate wil be invalid.",
		},
		"invalid_before": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "The date before which certificate is invalid.",
		},
		"issued": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"issuer": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"key_type": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"key_size": {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
			ForceNew: true,
			ValidateFunc: validation.StringInSlice([]string{"1024", "1536", "2048", "4096", "8192",
				"prime256v1", "secp384r1", "secp521r1"}, false),
		},
		"key_usage": {
			Type:        schema.TypeSet,
			Optional:    true,
			ForceNew:    true,
			Description: "Detailed key usage descriptions can be found in RFC 5280.",
			Elem: &schema.Schema{
				Type: schema.TypeString,
				ValidateFunc: validation.StringInSlice(
					[]string{
						"digital-signature",
						"content-commitment",
						"key-encipherment",
						"data-encipherment",
						"key-agreement",
						"key-cert-sign",
						"crl-sign",
						"encipher-only",
						"decipher-only",
						"dvcs",
						"server-gated-crypto",
						"ocsp-sign",
						"timestamp",
						"ipsec-user",
						"ipsec-tunnel",
						"ipsec-end-system",
						"email-protect",
						"code-sign",
						"tls-server",
						"tls-client",
					}, false)},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"locality": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "Locality Name (eg, city).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyName: PropName("Name of the certificate. Name can be edited."),
		"organization": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "Organizational Unit Name (eg, section)",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"private_key": {
			Type:     schema.TypeBool,
			Computed: true,
		},
		"req_fingerprint": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"revoked": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"scep_url": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"serial_number": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"sign": {
			Type:          schema.TypeSet,
			Optional:      true,
			ForceNew:      true,
			ConflictsWith: []string{"sign_via_scep"},
			Elem: &schema.Resource{
				Schema: map[string]*schema.Schema{
					"ca": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "Which CA to use if signing issued certificates.",
					},
					"ca_crl_host": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "CRL host if issuing CA certificate.",
					},
					// "ca_on_smart_card": {
					// 	Type:        schema.TypeString,
					// 	Optional:    true,
					// 	Description: "",
					// },
					// We do not change the name of the certificate after signing so that there is non empty plan.
					// "name": {
					// 	Type:        schema.TypeString,
					// 	Optional:    true,
					// 	Description: "What name to assign to issued certificate.",
					// },
				},
			},
		},
		"sign_via_scep": {
			Type:          schema.TypeSet,
			Optional:      true,
			ForceNew:      true,
			ConflictsWith: []string{"sign"},
			Elem: &schema.Resource{
				Schema: map[string]*schema.Schema{
					"scep_url": {
						Type:         schema.TypeString,
						Required:     true,
						ForceNew:     true,
						ValidateFunc: validation.IsURLWithScheme([]string{"http"}),
						Description:  "HTTP URL to the SCEP server.",
					},
					"challenge_password": {
						Type:        schema.TypeString,
						Optional:    true,
						Sensitive:   true,
						ForceNew:    true,
						Description: "A challenge password.",
					},
					"ca_identity": {
						Type:        schema.TypeString,
						Optional:    true,
						ForceNew:    true,
						Description: "SCEP CA identity.",
					},
					"on_smart_card": {
						Type:        schema.TypeBool,
						Optional:    true,
						ForceNew:    true,
						Description: "Whether to store a private key on smart card if hardware supports it.",
					},
					"refresh": {
						Type:        schema.TypeBool,
						Optional:    true,
						Default:     true,
						ForceNew:    true,
						Description: "Check certificate expiration and refresh it if expired.",
					},
				},
			},
		},
		"skid": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Subject Key Identifier.",
		},
		"smart_card_key": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"state": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "State or Province Name (full name).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"status": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Shows current status of scep client.",
		},
		"subject_alt_name": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "SANs (subject alternative names).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		// The list of services depends on the RouterOS version, so the schema does not check it.
		"trust_store": {
			Type:     schema.TypeSet,
			Optional: true,
			Computed: true,
			MinItems: 1,
			Elem:     &schema.Schema{Type: schema.TypeString},
			Description: "Services that use the certificate as a trusted authority, for example `fetch` and `www`, or " +
				"`all`, which is the default. Available in RouterOS starting from version 7.21.",
		},
		"trusted": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "If set to yes certificate is included 'in trusted certificate chain'.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"unit": {
			Type:             schema.TypeString,
			Optional:         true,
			ForceNew:         true,
			Description:      "Organizational Unit Name (eg, section).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
	}

	certImport := func(ctx context.Context, attrBlock any, d *schema.ResourceData, m interface{}) (result diag.Diagnostics) {
		bl := attrBlock.(*schema.Set).List()[0].(map[string]interface{})
		var resUrl = &URL{Path: resSchema[MetaResourcePath].Default.(string)}
		if m.(Client).GetTransport() == TransportREST {
			resUrl.Path += "/import"
		}

		// The read makes RouterOS list a file that was uploaded a moment ago. See waitForFile.
		for _, attribute := range []string{"cert_file_name", "key_file_name"} {
			if file := bl[attribute].(string); file != "" {
				if _, _, err := readFile(file, m.(Client)); err != nil {
					return diag.FromErr(err)
				}
			}
		}

		if data := bl["cert_file_content"].(string); data != "" {
			// Validation
			if bl["cert_file_name"].(string) != "" {
				return diag.Errorf("%q: conflicts with %s", "cert_file_content", "cert_file_name")
			}

			name, err := uuid.GenerateUUID()
			if err != nil {
				return diag.FromErr(err)
			}

			certFileId, diags := fileCreate(ctx, name, data, m)
			if diags != nil {
				return diags
			}

			ColorizedDebug(ctx, fmt.Sprintf("The certificate has been placed on file '%v'", name))

			bl["cert_file_name"] = name

			defer func() {
				diags = fileDelete(ctx, certFileId, m)
				if diags != nil {
					ColorizedMessage(ctx, ERROR, "Certificate file deletion error", map[string]interface{}{"diags": diags})
				}
			}()
		}

		if data := bl["key_file_content"].(string); data != "" {
			// Validation
			if bl["key_file_name"].(string) != "" {
				return diag.Errorf("%q: conflicts with %s", "key_file_content", "key_file_name")
			}

			name, err := uuid.GenerateUUID()
			if err != nil {
				return diag.FromErr(err)
			}

			bl["key_file_name"] = name

			keyFileId, diags := fileCreate(ctx, name, data, m)
			if diags != nil {
				return diags
			}

			ColorizedDebug(ctx, fmt.Sprintf("The private key has been placed on file '%v'", name))

			// RouterOS deletes the file itself only after a successful import, and RouterOS 7.12 never does.
			defer func() {
				if diags := fileDelete(ctx, keyFileId, m); diags != nil {
					ColorizedMessage(ctx, ERROR, "Private key file deletion error", map[string]interface{}{"diags": diags})
				}
			}()
		}

		params := MikrotikItem{KeyName: d.Get(KeyName).(string), "file-name": bl["cert_file_name"].(string)}
		if trustStore := d.Get("trust_store").(*schema.Set).List(); len(trustStore) > 0 {
			params["trust-store"] = ListToString(trustStore)
		}
		if passwd, ok := bl["passphrase"]; ok {
			params["passphrase"] = passwd.(string)
		}

		// RouterOS trusts an imported certificate by default. Before RouterOS 7.15, the import cannot change that.
		trusted := MikrotikItem{}
		if !d.GetRawConfig().GetAttr("trusted").IsNull() {
			trusted["trusted"] = BoolToMikrotikJSON(d.Get("trusted").(bool))
		}
		importTakesTrusted, err := routerOSVersionAtLeast("7.15")
		if err != nil {
			return diag.FromErr(err)
		}
		if importTakesTrusted {
			maps.Copy(params, trusted)
		}

		before, after, err := importCertificates(resUrl, params, m.(Client))
		if err != nil {
			return diag.FromErr(err)
		}
		added := addedCertificateIds(before, after, d.Get(KeyName).(string))
		// Terraform deletes the certificates of a failed create only if they are in the state.
		defer func() {
			if result.HasError() && d.Id() == "" {
				result = append(result, deleteUnusedCertificates(added, before, m.(Client))...)
			}
		}()

		certId, err := importedCertificateId(after, added, d.Get(KeyName).(string), d.Get("common_name").(string))
		if err != nil {
			return diag.FromErr(err)
		}
		isImported := func(id string) bool { return id == certId }
		chain := slices.DeleteFunc(slices.Clone(added), isImported)

		// If the create fails after this, the next apply deletes the certificates in the state and imports them again.
		// Terraform must not delete a certificate that was on the router before.
		d.SetId(certId)
		if err := d.Set("chain_ids", chain); err != nil {
			return diag.FromErr(err)
		}
		if !slices.ContainsFunc(added, isImported) {
			defer func() {
				if result.HasError() {
					d.SetId("")
				}
			}()
		}

		if len(trusted) > 0 && !importTakesTrusted {
			for _, id := range append([]string{certId}, chain...) {
				_, err := UpdateItem(&ItemId{Id, id}, resSchema[MetaResourcePath].Default.(string), trusted, m.(Client))
				if err != nil {
					return diag.FromErr(err)
				}
			}
		}

		keyFile := bl["key_file_name"].(string)
		if keyFile != "" {
			params = MikrotikItem{KeyName: d.Get(KeyName).(string), "file-name": keyFile}
			if passwd, ok := bl["passphrase"]; ok {
				params["passphrase"] = passwd.(string)
			}

			// Import key
			err := m.(Client).SendRequest(crudImport, resUrl, params, nil)
			if err != nil {
				return diag.FromErr(err)
			}
		}

		diags := ResourceRead(ctx, resSchema, d, m)
		// RouterOS reports success when it does not import the key.
		if keyFile != "" && !diags.HasError() && !d.Get("private_key").(bool) {
			diags = append(diags, diag.Errorf("RouterOS did not import the private key of the certificate %q. "+
				"Make sure that the passphrase is correct and that the key belongs to the certificate.", d.Get(KeyName))...)
		}
		return diags
	}

	resCreate := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		var diags diag.Diagnostics
		var cmdBlock any // User config for certificate signing
		var crudMethod crudMethod
		var command string // MikroTik command to sign certificate
		var ok bool

		if _, ok = d.GetOk("import"); !ok {
			// Run DefaultCreate.
			addCertificateMutex.Lock()
			diags = ResourceCreate(ctx, resSchema, d, m)
			addCertificateMutex.Unlock()
			if diags.HasError() {
				return diags
			}
		}

		var params MikrotikItem // Parameters for MikroTik command

		if cmdBlock, ok = d.GetOk("sign"); ok {
			// {"number":"*54", ca: "Test-CA"}
			params = MikrotikItem{"number": d.Id()}
			crudMethod = crudSign
			// https://router/rest/certificate/sign
			command = "/sign"
		} else if cmdBlock, ok = d.GetOk("sign_via_scep"); ok {
			params = MikrotikItem{"template": d.Get("name").(string)}
			crudMethod = crudSignViaScep
			// https://router/rest/certificate/add-scep
			command = "/add-scep"
		} else if cmdBlock, ok = d.GetOk("import"); ok {
			return certImport(ctx, cmdBlock, d, m)
		} else {
			return diags
		}

		// []interface{map[string]interface{...}}
		for k, v := range cmdBlock.(*schema.Set).List()[0].(map[string]interface{}) {
			k = SnakeToKebab(k)
			switch v := v.(type) {
			case string:
				if v == "" {
					continue
				}
				params[k] = v
			case bool:
				params[k] = BoolToMikrotikJSON(v)
			default:
				panic("ResourceSystemCertificate resCreate: unhandled type switch")
			}
		}

		var resUrl = &URL{
			Path: resSchema[MetaResourcePath].Default.(string),
		}
		if m.(Client).GetTransport() == TransportREST {
			resUrl.Path += command
		}

		err := m.(Client).SendRequest(crudMethod, resUrl, params, nil)
		if err != nil {
			return diag.FromErr(err)
		}

		return ResourceRead(ctx, resSchema, d, m)
	}

	resDelete := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		// {"number":"*54"}
		item := MikrotikItem{"numbers": d.Id()}

		var resUrl = &URL{
			Path: resSchema[MetaResourcePath].Default.(string),
		}
		var method crudMethod = crudRemove
		// RouterOS 7.21 and later also return "ca" for an imported certificate if they have the private key of its issuer.
		// A revoked certificate stays on the router.
		_, isImported := d.GetOk("import")
		_, hasCa := d.State().Attributes["ca"]
		revoke := hasCa && !isImported
		if revoke {
			// Not Root CA.
			method = crudRevoke
		}

		if m.(Client).GetTransport() == TransportREST {
			if revoke {
				// Not Root CA.
				resUrl.Path += "/issued-revoke"
			} else {
				// Root CA.
				resUrl.Path += "/remove"
			}
		}

		err := m.(Client).SendRequest(method, resUrl, item, nil)
		if err != nil {
			return diag.FromErr(err)
		}

		var chain []string
		for _, id := range d.Get("chain_ids").([]interface{}) {
			chain = append(chain, id.(string))
		}
		if diags := deleteUnusedCertificates(chain, nil, m.(Client)); diags.HasError() {
			return diags
		}

		d.SetId("")
		return nil
	}

	return &schema.Resource{
		CreateContext: resCreate,
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: resDelete,
		CustomizeDiff: customdiff.All(
			// RouterOS does not export certificates, so the default is a value here. A new certificate has it.
			planWithRouter(resSchema[MetaResourcePath].Default.(string), "trust_store",
				func(*schema.ResourceDiff, Client) (interface{}, error) { return []interface{}{"all"}, nil }),
			// Only the import of a new certificate sets chain_ids. The SDK plans a change of an empty computed list.
			func(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
				if d.Id() == "" {
					return nil
				}
				return d.Clear("chain_ids")
			},
		),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}

// addCertificateMutex keeps the certificates of other resources out of the result of importCertificates.
var addCertificateMutex sync.Mutex

// importCertificates imports a file and returns all certificates on the router before and after the import.
func importCertificates(url *URL, params MikrotikItem, c Client) (before, after []MikrotikItem, err error) {
	addCertificateMutex.Lock()
	defer addCertificateMutex.Unlock()

	known, err := ReadItems(nil, "/certificate", c)
	if err != nil {
		return nil, nil, err
	}
	if err := c.SendRequest(crudImport, url, params, nil); err != nil {
		return nil, nil, err
	}
	all, err := ReadItems(nil, "/certificate", c)
	if err != nil {
		return nil, nil, err
	}
	return *known, *all, nil
}

// addedCertificateIds returns the IDs of the certificates that an import with this name added, in the order of the file.
//
// RouterOS 7.19 and later give each certificate of a file the same name. Older versions name them "name", "name_1",
// "name_2". The name excludes a certificate that something other than Terraform added at the same time.
func addedCertificateIds(before, after []MikrotikItem, name string) []string {
	importedName := regexp.MustCompile("^" + regexp.QuoteMeta(name) + `(_\d+)?$`)

	var ids []string
	for _, certificate := range after {
		isCertificate := func(known MikrotikItem) bool { return known.GetID(Id) == certificate.GetID(Id) }
		if importedName.MatchString(certificate[KeyName]) && !slices.ContainsFunc(before, isCertificate) {
			ids = append(ids, certificate.GetID(Id))
		}
	}
	return ids
}

// importedCertificateId returns the ID of the certificate that the configuration describes. The parameter added has the IDs
// of the certificates from the import.
//
// The common name tells the certificate from the other certificates of the file, because RouterOS gives the name to the
// first certificate that it adds. That can be an intermediate certificate if the router already has the certificate.
// RouterOS reports success then. The certificate with this name is the result, if there is exactly one.
func importedCertificateId(certificates []MikrotikItem, added []string, name, commonName string) (string, error) {
	var known []string
	for _, certificate := range certificates {
		// A certificate can have no common name.
		hasOtherCommonName := commonName != "" && certificate["common-name"] != "" && certificate["common-name"] != commonName
		if certificate[KeyName] != name || hasOtherCommonName {
			continue
		}
		if slices.Contains(added, certificate.GetID(Id)) {
			return certificate.GetID(Id), nil
		}
		known = append(known, certificate.GetID(Id))
	}

	switch len(known) {
	case 0:
		return "", fmt.Errorf("RouterOS did not import a certificate with the name %q and the common name %q. Possible reasons: "+
			"the file has no such certificate, it is not the first certificate in the file, the passphrase is wrong, or the "+
			"router has the same certificate with another name", name, commonName)
	case 1:
		return known[0], nil
	default:
		return "", fmt.Errorf("RouterOS did not import a certificate, and more than one certificate has the name %q", name)
	}
}

// deleteUnusedCertificates deletes the certificates with these IDs, except the issuers of other certificates on the router.
// RouterOS itself deletes an issuer without a check. The certificates in the parameter independent were on the router
// without these issuers, so they do not need them.
func deleteUnusedCertificates(ids []string, independent []MikrotikItem, c Client) diag.Diagnostics {
	if len(ids) == 0 {
		return nil
	}
	certificates, err := ReadItems(nil, "/certificate", c)
	if err != nil {
		return diag.FromErr(err)
	}

	var unused, kept []MikrotikItem
	for _, certificate := range *certificates {
		isCertificate := func(other MikrotikItem) bool { return other.GetID(Id) == certificate.GetID(Id) }
		if slices.Contains(ids, certificate.GetID(Id)) {
			unused = append(unused, certificate)
		} else if !slices.ContainsFunc(independent, isCertificate) {
			kept = append(kept, certificate)
		}
	}
	// The issuer of a kept certificate is also kept, so its own issuer is too.
	for i := 0; i < len(kept); i++ {
		unused = slices.DeleteFunc(unused, func(certificate MikrotikItem) bool {
			isUsed := isIssuedBy(kept[i], certificate)
			if isUsed {
				kept = append(kept, certificate)
			}
			return isUsed
		})
	}

	var diags diag.Diagnostics
	for _, certificate := range unused {
		id := &ItemId{Id, certificate.GetID(Id)}
		if err := DeleteItem(id, "/certificate", c); err != nil {
			// RouterOS 7.21 and later delete a certificate together with its issuer if they have the private key of the issuer.
			if left, readErr := ReadItems(id, "/certificate", c); readErr == nil && len(*left) == 0 {
				continue
			}
			diags = append(diags, diag.Errorf("cannot delete the certificate %q with the ID %s, which came from the same file. "+
				"Delete it on the router: %v", certificate[KeyName], certificate.GetID(Id), err)...)
		}
	}
	return diags
}

// isIssuedBy compares the names if one of the certificates has no key identifier. It is then also true if the common name of
// the issuer is only the start of another name, or if the issuer has none, so that an issuer in use is never missed.
func isIssuedBy(certificate, issuer MikrotikItem) bool {
	if certificate["akid"] != "" && issuer["skid"] != "" {
		return certificate["akid"] == issuer["skid"]
	}
	return issuer["common-name"] == "" || strings.Contains(certificate["issuer"], "CN="+issuer["common-name"])
}
