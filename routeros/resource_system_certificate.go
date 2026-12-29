package routeros

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/go-uuid"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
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
		MetaSkipFields:   PropSkipFields("import", "sign", "sign_via_scep", "cert_file_content", "key_file_content"),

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

		certificatesWithName := func() (*[]MikrotikItem, error) {
			return ReadItemsFiltered([]string{"name=" + d.Get(KeyName).(string)},
				resSchema[MetaResourcePath].Default.(string), m.(Client))
		}
		before, err := certificatesWithName()
		if err != nil {
			return diag.FromErr(err)
		}

		// Import certificate
		err = m.(Client).SendRequest(crudImport, resUrl, params, nil)
		if err != nil {
			return diag.FromErr(err)
		}

		after, err := certificatesWithName()
		if err != nil {
			return diag.FromErr(err)
		}
		certId, isNew, err := importedCertificateId(*before, *after, d.Get(KeyName).(string))
		if err != nil {
			return diag.FromErr(err)
		}
		// If the create fails after this, the next apply deletes the certificate in the state and imports it again.
		// Terraform must not delete a certificate that was on the router before.
		d.SetId(certId)
		if !isNew {
			defer func() {
				if result.HasError() {
					d.SetId("")
				}
			}()
		}

		if len(trusted) > 0 && !importTakesTrusted {
			_, err := UpdateItem(&ItemId{Id, d.Id()}, resSchema[MetaResourcePath].Default.(string), trusted, m.(Client))
			if err != nil {
				return diag.FromErr(err)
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
			diags = ResourceCreate(ctx, resSchema, d, m)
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
		if _, ok := d.State().Attributes["ca"]; ok {
			// Not Root CA.
			method = crudRevoke
		}

		if m.(Client).GetTransport() == TransportREST {
			if _, ok := d.State().Attributes["ca"]; ok {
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

		d.SetId("")
		return nil
	}

	return &schema.Resource{
		CreateContext: resCreate,
		ReadContext:   DefaultRead(resSchema),
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: resDelete,
		// RouterOS does not export certificates, so the default is a value here. A new certificate has it.
		CustomizeDiff: planWithRouter(resSchema[MetaResourcePath].Default.(string), "trust_store",
			func(*schema.ResourceDiff, Client) (interface{}, error) { return []interface{}{"all"}, nil }),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema: resSchema,
	}
}

// importedCertificateId returns the ID of the certificate from an import, and whether the import added that certificate.
// The parameters before and after are the certificates with this name on the router.
//
// The file can also have the intermediate certificates. RouterOS 7.19 and later give them the same name, and list the
// certificates in the order of the file, so the first new certificate is the result. RouterOS reports success when it does
// not import a certificate, for example because the router already has it. Then the certificate with this name is the
// result, if there is exactly one.
func importedCertificateId(before, after []MikrotikItem, name string) (id string, isNew bool, err error) {
	for _, certificate := range after {
		isKnown := func(known MikrotikItem) bool { return known.GetID(Id) == certificate.GetID(Id) }
		if !slices.ContainsFunc(before, isKnown) {
			return certificate.GetID(Id), true, nil
		}
	}

	switch len(after) {
	case 0:
		return "", false, fmt.Errorf("RouterOS did not import a certificate with the name %q. Possible reasons: the file has "+
			"no certificate, the passphrase is wrong, or the router has the same certificate with another name", name)
	case 1:
		return after[0].GetID(Id), false, nil
	default:
		return "", false, fmt.Errorf("RouterOS did not import a certificate, and more than one certificate has the name %q", name)
	}
}
