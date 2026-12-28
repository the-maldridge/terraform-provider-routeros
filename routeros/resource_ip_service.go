package routeros

import (
	"context"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

/*
  {
    ".id": "*0",
    "address": "",
    "disabled": "false",
    "invalid": "false",
    "name": "telnet",
    "port": "23",
    "vrf": "main"
  },
  {
    ".id": "*6",
    "address": "",
    "certificate": "https-cert",
    "disabled": "false",
    "invalid": "false",
    "name": "www-ssl",
    "port": "443",
    "tls-version": "any",
    "vrf": "main"
  },
*/

// https://help.mikrotik.com/docs/display/ROS/Services
func ResourceIpService() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/service"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("numbers"),

		"address": {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "List of IP/IPv6 prefixes from which the service is accessible.",
			Deprecated:  DeprecatedInfo("7.24"),
			DiffSuppressFunc: func(k, oldValue, newValue string, d *schema.ResourceData) bool {
				if oldValue == "" && newValue == "0.0.0.0/0" {
					return false
				}
				return oldValue == newValue
			},
		},
		"available_from": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "List of IP/IPv6 prefixes from which the service is accessible. Available in RouterOS " +
				"starting from version 7.24, where it replaced `address`.",
			DiffSuppressFunc: func(k, oldValue, newValue string, d *schema.ResourceData) bool {
				if oldValue == "" && newValue == "0.0.0.0/0" {
					return false
				}
				return oldValue == newValue
			},
		},
		"certificate": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "The name of the certificate used by a particular service. Applicable only for services " +
				"that depend on certificates ( www-ssl, api-ssl ).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyDisabled: PropDisabledRw,
		KeyDynamic:  PropDynamicRo,
		KeyInvalid:  PropInvalidRo,
		"max_sessions": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "Maximum number of concurrent connections to a particular service. This option is available in RouterOS starting from version 7.16.",
			ValidateFunc:     validation.IntAtLeast(1),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"name": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Service name.",
		},
		"numbers": {
			Type:     schema.TypeString,
			Required: true,
			ForceNew: true,
			Description: "The name of the service whose settings will be changed ( api, api-ssl, ftp, reverse-proxy, " +
				"ssh, telnet, winbox, www, www-ssl ).",
			ValidateDiagFunc: ValidationMultiValInSlice([]string{"api", "api-ssl", "ftp", "reverse-proxy", "ssh",
				"telnet", "winbox", "www", "www-ssl"}, false, false)},
		"port": {
			Type:         schema.TypeInt,
			Required:     true,
			Description:  "The port particular service listens on.",
			ValidateFunc: validation.IntBetween(1, 65535),
		},
		"proto": {
			Type:     schema.TypeString,
			Computed: true,
		},
		"tls_version": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Specifies which TLS versions to allow by a particular service.",
			ValidateFunc:     validation.StringInSlice([]string{"any", "only-1.2"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyVrf: PropVrfRw,
	}

	// RouterOS does not return numbers, which is the name of the service. An import gets it from here.
	read := func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		diags := ResourceRead(ctx, resSchema, d, m)
		if diags.HasError() || d.Id() == "" {
			return diags
		}
		return append(diags, diag.FromErr(d.Set("numbers", d.Get("name")))...)
	}

	return &schema.Resource{
		// Every service exists on the router, so create updates the row that an import by name finds.
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			d.SetId("name=" + d.Get("numbers").(string))
			if _, err := ImportStateCustomContext(resSchema)(ctx, d, m); err != nil {
				d.SetId("")
				return diag.FromErr(err)
			}
			if diags := ResourceUpdate(ctx, resSchema, d, m); diags.HasError() {
				d.SetId("")
				return diags
			}
			return read(ctx, d, m)
		},
		ReadContext:   read,
		UpdateContext: DefaultUpdate(resSchema),
		DeleteContext: DefaultSystemDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		Schema:        resSchema,
		SchemaVersion: 1,
		StateUpgraders: []schema.StateUpgrader{
			{
				// Version 0 used the service name as the id.
				Type:    (&schema.Resource{Schema: resSchema}).CoreConfigSchema().ImpliedType(),
				Upgrade: stateMigrationNameToId(resSchema[MetaResourcePath].Default.(string)),
				Version: 0,
			},
		},
	}
}
