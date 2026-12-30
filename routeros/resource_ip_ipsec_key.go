package routeros

import (
	"context"
	"errors"
	"maps"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

/*
  {
    ".id": "*1",
    "key-size": "1024", <<<< !!! /ip/ipsec/key/generate-key name=new-key key-size=   2048     4096     8192
    "name": "new-key",
    "private-key": "true",
    "rsa": "true"
  }
*/

// newIpsecKeyNeedsLargerSize rejects a new key of 1024 bits. RouterOS cannot generate such a key, but it can import one
// from a file, so an existing key of this size is valid.
func newIpsecKeyNeedsLargerSize(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	if d.HasChange("key_size") && d.Get("key_size").(int) == 1024 {
		return errors.New("RouterOS cannot generate a key with `key_size = 1024`. Set `key_size` to 2048, 4096 or 8192")
	}
	return nil
}

// ResourceIpIpsecKey manages an RSA key. RouterOS 7.20 moved the RSA keys from /ip/ipsec/key to /ip/ipsec/key/rsa. Both
// menus have the same commands, and a key keeps its ID when the router is upgraded.
//
// https://help.mikrotik.com/docs/display/ROS/IPsec#IPsec-Keys
func ResourceIpIpsecKey() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/ipsec/key"),
		MetaId:           PropId(Id),
		MetaSkipFields:   PropSkipFields("private_key", "rsa"),

		"key_size": {
			Type:             schema.TypeInt,
			Required:         true,
			ForceNew:         true,
			Description:      "Size of this key. A new key can have 2048, 4096 or 8192 bits. `1024` is valid only for an existing key.",
			ValidateFunc:     validation.IntInSlice([]int{1024, 2048, 4096, 8192}),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyName: PropName(""),
	}

	rsaMenuSchema := maps.Clone(resSchema)
	rsaMenuSchema[MetaResourcePath] = PropResourcePath("/ip/ipsec/key/rsa")

	routerSchema := func() (map[string]*schema.Schema, error) {
		atLeast720, err := routerOSVersionAtLeast("7.20")
		if atLeast720 {
			return rsaMenuSchema, err
		}
		return resSchema, err
	}

	type schemaFunc = func(context.Context, map[string]*schema.Schema, *schema.ResourceData, interface{}) diag.Diagnostics
	withRouterSchema := func(run schemaFunc) func(context.Context, *schema.ResourceData, interface{}) diag.Diagnostics {
		return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			s, err := routerSchema()
			if err != nil {
				return diag.FromErr(err)
			}
			return run(ctx, s, d, m)
		}
	}

	return &schema.Resource{
		CreateContext: withRouterSchema(func(ctx context.Context, s map[string]*schema.Schema, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			return ResourceCreateAndWait(ctxSetCrudMethod(ctx, crudGenerateKey), s, d, m, d.Timeout(schema.TimeoutCreate))
		}),
		ReadContext: withRouterSchema(ResourceRead),
		UpdateContext: withRouterSchema(func(ctx context.Context, s map[string]*schema.Schema, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			// RouterOS rejects key-size in an update. A new key_size replaces the key.
			updateSchema := maps.Clone(s)
			updateSchema[MetaSkipFields] = PropSkipFields("private_key", "rsa", "key_size")
			return ResourceUpdate(ctx, updateSchema, d, m)
		}),
		DeleteContext: withRouterSchema(ResourceDelete),
		CustomizeDiff: newIpsecKeyNeedsLargerSize,

		Importer: &schema.ResourceImporter{
			StateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) ([]*schema.ResourceData, error) {
				s, err := routerSchema()
				if err != nil {
					return nil, err
				}
				return ImportStateCustomContext(s)(ctx, d, m)
			},
		},

		Schema: resSchema,
	}
}
