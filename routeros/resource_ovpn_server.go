package routeros

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

/*
  RouterOS before 7.17:
  {
    "auth": "sha1,md5,sha256,sha512",
    "certificate": "root-cert",
    "cipher": "blowfish128,aes128-cbc",
    "default-profile": "default",
    "enable-tun-ipv6": "false",
    "enabled": "true",
    "ipv6-prefix-len": "64",
    "keepalive-timeout": "60",
    "mac-address": "FE:01:63:24:35:19",
    "max-mtu": "1500",
    "mode": "ip",
    "netmask": "24",
    "port": "1194",
    "protocol": "tcp",
    "redirect-gateway": "disabled",
    "reneg-sec": "3600",
    "require-client-certificate": "true",
    "tls-version": "only-1.2",
    "tun-server-ipv6": "::"
  }

  RouterOS 7.17 and later:
  [
    {
      ".id": "*1",
      "auth": "sha1,md5,sha256,sha512",
      "certificate": "*0",
      "cipher": "blowfish128,aes128-cbc",
      "default-profile": "default",
      "disabled": "true",
      "enable-tun-ipv6": "false",
      "inactive": "false",
      "ipv6-prefix-len": "64",
      "keepalive-timeout": "60",
      "mac-address": "FE:4D:1A:87:5B:43",
      "max-mtu": "1500",
      "mode": "ip",
      "name": "ovpn-server1",
      "netmask": "24",
      "port": "1194",
      "protocol": "tcp",
      "push-routes": "",
      "push-routes-ipv6": "",
      "redirect-gateway": "disabled",
      "reneg-sec": "3600",
      "require-client-certificate": "false",
      "tls-version": "any",
      "tun-server-ipv6": "::",
      "user-auth-method": "pap",
      "vrf": "main"
    }
  ]
*/

const (
	openVPNServerPath = "/interface/ovpn-server/server"

	// openVPNServerSettingsId is the ID that SystemResourceRead gives to the settings menu of RouterOS before 7.17.
	openVPNServerSettingsId = "interface.ovpn-server.server"

	// openVPNServerDefaultName is the name that RouterOS gives to the server when an upgrade to 7.17 or later converts
	// the settings menu.
	openVPNServerDefaultName = "ovpn-server1"
)

// ResourceOpenVPNServer manages an OpenVPN server. RouterOS 7.17 changed the menu from one set of settings to a list of
// servers. Without a name, the resource manages the settings, or the server ovpn-server1 of the list.
//
// https://help.mikrotik.com/docs/display/ROS/OpenVPN
func ResourceOpenVPNServer() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath(openVPNServerPath),
		MetaId:           PropId(Id),

		"auth": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"md5", "sha1", "null", "sha256", "sha512"}, false),
			},
			Description:      "Authentication methods that the server will accept.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"certificate": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Name of the certificate that the OVPN server will use.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"cipher": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type: schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{
					"null", "aes128-cbc", "aes128-gcm", "aes192-cbc", "aes192-gcm", "aes256-cbc", "aes256-gcm", "blowfish128",
					// Backward compatibility with ROS v7.7
					"aes128", "aes192", "aes256",
				}, false),
			},
			Description:      `Allowed ciphers.`,
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyComment: {
			Type:        schema.TypeString,
			Optional:    true,
			Description: "Comment of the server (available since RouterOS 7.17).",
		},
		"default_profile": {
			Type:        schema.TypeString,
			Optional:    true,
			Default:     "default",
			Description: "Default profile to use.",
		},
		"enable_tun_ipv6": {
			Type:        schema.TypeBool,
			Optional:    true,
			Default:     false,
			Description: "Specifies if IPv6 IP tunneling mode should be possible with this OVPN server.",
		},
		KeyEnabled: PropEnabled("Defines whether the OVPN server is enabled or not."),
		KeyInactive: {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Whether the server is inactive (available since RouterOS 7.17).",
		},
		"ipv6_prefix_len": {
			Type:     schema.TypeInt,
			Optional: true,
			Default:  64,
			Description: "Length of IPv6 prefix for IPv6 address which will be used when generating OVPN interface " +
				"on the server side.",
			ValidateFunc: validation.IntBetween(1, 128),
		},
		"keepalive_timeout": {
			Type:     schema.TypeString,
			Optional: true,
			Default:  "60",
			Description: "Defines  the time period (in seconds) after which the router is starting to send  " +
				"keepalive packets every second. If no traffic and no keepalive  responses have come for " +
				"that period of time (i.e. 2 *  keepalive-timeout), not responding client is proclaimed " +
				"disconnected",
			DiffSuppressFunc: TimeEqual,
		},
		// Computed only???
		"mac_address": {
			Type:        schema.TypeString,
			Optional:    true,
			Computed:    true,
			Description: "Automatically generated MAC address of the server.",
		},
		"max_mtu": {
			Type:     schema.TypeInt,
			Optional: true,
			Default:  1500,
			Description: "Maximum Transmission Unit. Max packet size that the OVPN interface will be able to send " +
				"without packet fragmentation.",
			ValidateFunc: validation.IntBetween(64, 65535),
		},
		"mode": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      "ip",
			Description:  "Layer3 or layer2 tunnel mode (alternatively tun, tap)",
			ValidateFunc: validation.StringInSlice([]string{"ip", "ethernet"}, false),
		},
		KeyName: {
			Type:     schema.TypeString,
			Optional: true,
			Computed: true,
			Description: "Name of the server (available since RouterOS 7.17). Without a name, the resource manages the " +
				"server `" + openVPNServerDefaultName + "`, and takes it over if it exists on the router.",
		},
		"netmask": {
			Type:         schema.TypeInt,
			Optional:     true,
			Default:      24,
			Description:  "Subnet mask to be applied to the client.",
			ValidateFunc: validation.IntBetween(0, 32),
		},
		"port": {
			Type:         schema.TypeInt,
			Optional:     true,
			Default:      1194,
			Description:  "Port to run the server on.",
			ValidateFunc: validation.IntBetween(1, 65535),
		},
		"protocol": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      "tcp",
			Description:  "indicates the protocol to use when connecting with the remote endpoint.",
			ValidateFunc: validation.StringInSlice([]string{"tcp", "udp"}, false),
		},
		"push_routes": {
			Type:             schema.TypeSet,
			Optional:         true,
			Elem:             &schema.Schema{Type: schema.TypeString},
			Description:      "Push routes to the VPN client (available since RouterOS 7.14).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"push_routes_ipv6": {
			Type:             schema.TypeSet,
			Optional:         true,
			Elem:             &schema.Schema{Type: schema.TypeString},
			Description:      "Push IPv6 routes to the VPN client (available since RouterOS 7.21).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"redirect_gateway": {
			Type:     schema.TypeSet,
			Optional: true,
			Elem: &schema.Schema{
				Type:         schema.TypeString,
				ValidateFunc: validation.StringInSlice([]string{"def1", "disabled", "ipv6"}, false),
			},
			Description: "Specifies what kind of routes the OVPN client must add to the routing table.\n  * def1 – Use " +
				"this flag to override the default gateway by using 0.0.0.0/1 and  128.0.0.0/1 rather " +
				"than 0.0.0.0/0. This has the benefit of overriding  but not wiping out the original " +
				"default gateway.\n  * disabled - Do not send redirect-gateway flags to the OVPN client.\n  * ipv6 " +
				"- Redirect IPv6 routing into the tunnel on the client side. This works  similarly to the " +
				"def1 flag, that is, more specific IPv6 routes are added  (2000::/4 and 3000::/4), " +
				"covering the whole IPv6 unicast space.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"reneg_sec": {
			Type:        schema.TypeInt,
			Optional:    true,
			Default:     3600,
			Description: "Renegotiate data channel key after n seconds (default=3600).",
		},
		"require_client_certificate": {
			Type:     schema.TypeBool,
			Optional: true,
			Default:  false,
			Description: "If set to yes, then the server checks whether the client's certificate belongs to the " +
				"same certificate chain.",
		},
		"tls_version": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      "any",
			Description:  "Specifies which TLS versions to allow.",
			ValidateFunc: validation.StringInSlice([]string{"any", "only-1.2"}, false),
		},
		"tun_server_ipv6": {
			Type:     schema.TypeString,
			Optional: true,
			Default:  "::",
			Description: "IPv6 prefix address which will be used when generating the OVPN interface on the server " +
				"side.",
		},
		"user_auth_method": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Authentication method for the users, `mschap2` or `pap` (available since RouterOS 7.17).",
			ValidateFunc:     validation.StringInSlice([]string{"mschap2", "pap"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		KeyVrf: {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "The VRF table this resource operates on (available since RouterOS 7.17).",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
	}

	return &schema.Resource{
		Description: `##### *<span style="color:red">This resource requires a minimum version of RouterOS 7.8!</span>*` + "\n\n" +
			"RouterOS before 7.17 has one OpenVPN server, which always exists. A destroy only removes it from the " +
			"Terraform state.\n\n" +
			"RouterOS 7.17 and later has a list of OpenVPN servers. Each resource manages one server of the list, and a " +
			"destroy removes the server from the router.",
		CreateContext: openVPNServerCrud(DefaultSystemCreate(resSchema), createOpenVPNServer(resSchema)),
		ReadContext:   openVPNServerCrud(DefaultSystemRead(resSchema), withOpenVPNServerId(DefaultRead(resSchema))),
		UpdateContext: openVPNServerCrud(DefaultSystemUpdate(resSchema), withOpenVPNServerId(DefaultUpdate(resSchema))),
		DeleteContext: openVPNServerCrud(DefaultSystemDelete(resSchema), withOpenVPNServerId(DefaultDelete(resSchema))),

		Importer: &schema.ResourceImporter{
			StateContext: importOpenVPNServer(resSchema),
		},

		Schema:        resSchema,
		SchemaVersion: 1,
		StateUpgraders: []schema.StateUpgrader{
			{
				Type:    ResourceOpenVPNServerV0().CoreConfigSchema().ImpliedType(),
				Upgrade: stateMigrationScalarToList("auth", "cipher", "redirect_gateway"),
				Version: 0,
			},
		},
	}
}

type openVPNServerCrudFunc = func(context.Context, *schema.ResourceData, interface{}) diag.Diagnostics

// openVPNServerCrud calls list if the router has a list of servers, and settings if it has one set of settings.
func openVPNServerCrud(settings, list openVPNServerCrudFunc) openVPNServerCrudFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		isList, err := routerOSVersionAtLeast("7.17")
		if err != nil {
			return diag.FromErr(err)
		}
		if !isList {
			return settings(ctx, d, m)
		}
		return list(ctx, d, openVPNServerListClient{m.(Client)})
	}
}

// openVPNServerListClient converts between the field enabled of the resource and the field disabled of the list.
type openVPNServerListClient struct {
	Client
}

func (c openVPNServerListClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	item = maps.Clone(item)
	replaceWithOpposite(item, KeyEnabled, KeyDisabled)

	if err := c.Client.SendRequest(method, url, item, result); err != nil {
		return err
	}

	switch result := result.(type) {
	case *MikrotikItem:
		replaceWithOpposite(*result, KeyDisabled, KeyEnabled)
	case *[]MikrotikItem:
		for _, server := range *result {
			replaceWithOpposite(server, KeyDisabled, KeyEnabled)
		}
	}
	return nil
}

func replaceWithOpposite(item MikrotikItem, oldName, newName string) {
	if value, ok := item[oldName]; ok {
		delete(item, oldName)
		item[newName] = BoolToMikrotikJSON(!BoolFromMikrotikJSON(value))
	}
}

// createOpenVPNServer adds a server to the list. Without a name, it takes over the default server if the router has it.
func createOpenVPNServer(s map[string]*schema.Schema) openVPNServerCrudFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if d.Get(KeyName).(string) != "" {
			return ResourceCreate(ctx, s, d, m)
		}

		servers, err := ReadItems(&ItemId{Name, openVPNServerDefaultName}, openVPNServerPath, m.(Client))
		if err != nil {
			return diag.FromErr(err)
		}
		if len(*servers) == 0 {
			if err := d.Set(KeyName, openVPNServerDefaultName); err != nil {
				return diag.FromErr(err)
			}
			return ResourceCreate(ctx, s, d, m)
		}

		d.SetId((*servers)[0].GetID(Id))
		diags := ResourceUpdate(ctx, s, d, m)
		if !diags.HasError() {
			// The API does not return the server after an update.
			diags = ResourceRead(ctx, s, d, m)
		}
		if diags.HasError() {
			// With an ID, Terraform marks the resource as tainted, and the next apply removes the server from the router.
			d.SetId("")
		}
		return diags
	}
}

// withOpenVPNServerId calls run with the ID of a server of the list. A state from RouterOS before 7.17, or from a
// provider that did not know the list, has the ID of the settings menu.
func withOpenVPNServerId(run openVPNServerCrudFunc) openVPNServerCrudFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
		if d.Id() == openVPNServerSettingsId {
			if err := replaceOpenVPNServerSettingsId(d, m.(Client)); err != nil {
				return diag.FromErr(err)
			}
		}
		return run(ctx, d, m)
	}
}

// replaceOpenVPNServerSettingsId sets the ID of the default server, or of the only server. If the list is empty, the old
// ID stays. It matches no server, so the caller handles the server as one that no longer exists.
func replaceOpenVPNServerSettingsId(d *schema.ResourceData, c Client) error {
	result, err := ReadItems(nil, openVPNServerPath, c)
	if err != nil {
		return err
	}

	servers := *result
	index := slices.IndexFunc(servers, func(server MikrotikItem) bool { return server[KeyName] == openVPNServerDefaultName })
	if index < 0 && len(servers) > 1 {
		var names []string
		for _, server := range servers {
			names = append(names, server[KeyName])
		}
		return fmt.Errorf("the router has %d OpenVPN servers (%v), and none has the name %v, so the server of this "+
			"resource is not clear. Remove the resource from the state with 'terraform state rm <address>'. Then import "+
			"the server with 'terraform import <address> <server name>'",
			len(servers), strings.Join(names, ", "), openVPNServerDefaultName)
	}

	if len(servers) > 0 {
		d.SetId(servers[max(index, 0)].GetID(Id))
	}
	return nil
}

// importOpenVPNServer accepts "." for the settings menu, and for the server that replaces it in the list. For a server of
// the list, it also accepts an ID, a name or field=value.
func importOpenVPNServer(s map[string]*schema.Schema) schema.StateContextFunc {
	return func(ctx context.Context, d *schema.ResourceData, m interface{}) ([]*schema.ResourceData, error) {
		isList, err := routerOSVersionAtLeast("7.17")
		if err != nil {
			return nil, err
		}
		if isList && d.Id() != "." {
			return ImportStateCustomContext(s)(ctx, d, m)
		}

		// The read that follows an import replaces this ID on a router with a list.
		d.SetId(openVPNServerSettingsId)
		return []*schema.ResourceData{d}, nil
	}
}
