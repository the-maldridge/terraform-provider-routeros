package routeros

import (
	"context"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/validation"
)

/*
{
  "allow-none-crypto": "false",
  "always-allow-password-login": "false",
  "forwarding-enabled": "no",
  "host-key-size": "2048",
  "strong-crypto": "false"
}
*/

// https://help.mikrotik.com/docs/display/ROS/SSH#SSH-SSHServer
func ResourceIpSSHServer() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath("/ip/ssh"),
		MetaId:           PropId(Id),

		"allow_none_crypto": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Whether to allow connection if cryptographic algorithms are set to none. " +
				"The parameter is not available in RouterOS v7.22 and later and is only sent to the router when explicitly configured.",
			ExactlyOneOf:     []string{"allow_none_crypto", "strong_crypto"},
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Deprecated:       DeprecatedInfo("7.22"),
		},
		"always_allow_password_login": {
			Type:     schema.TypeBool,
			Optional: true,
			Description: "Whether to allow password login at the same time when public key authorization is " +
				"configured for a user. The parameter is not available in RouterOS v7.21 and later, use " +
				"`password_authentication` instead. It is only sent to the router when explicitly configured.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			Deprecated:       DeprecatedInfo("7.21"),
			ConflictsWith:    []string{"password_authentication"},
		},
		"ciphers": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Allow to configure SSH ciphers.",
			ValidateFunc:     validation.StringInSlice([]string{"3des-cbc", "aes-cbc", "aes-ctr", "aes-gcm", "auto"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"forwarding_enabled": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Allows to control which SSH forwarding method to allow:" +
				"\n  * no - SSH forwarding is disabled;" +
				"\n  * local - Allow SSH clients to originate connections from the server(router), this setting controls also dynamic forwarding;" +
				"\n  * remote - Allow SSH clients to listen on the server(router) and forward incoming connections;" +
				"\n  * both - Allow both local and remote forwarding methods.",
			ValidateFunc:     validation.StringInSlice([]string{"both", "local", "no", "remote"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"host_key_fingerprint": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Fingerprint of the router host key. Available in RouterOS starting from version 7.25.",
		},
		"host_key_size": {
			Type:             schema.TypeInt,
			Optional:         true,
			Description:      "RSA key size when host key is being regenerated.",
			ValidateFunc:     validation.IntInSlice([]int{1024, 1536, 2048, 4096, 8192}),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"host_key_type": {
			Type:             schema.TypeString,
			Optional:         true,
			Description:      "Select host key type.",
			ValidateFunc:     validation.StringInSlice([]string{"rsa", "ed25519"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"known_hosts_trusted_subnets": {
			Type:        schema.TypeSet,
			Optional:    true,
			Description: "Subnets whose host keys are trusted by the SSH client. Available in RouterOS starting from version 7.25.",
			Elem:        &schema.Schema{Type: schema.TypeString},
		},
		"known_hosts_validation": {
			Type:             schema.TypeBool,
			Optional:         true,
			Description:      "Whether the SSH client verifies host keys. Available in RouterOS starting from version 7.25.",
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"password_authentication": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Password login: `yes` (always), `yes-if-no-key` (only for users without a public key) " +
				"or `no` (never). Available in RouterOS starting from version 7.21.",
			ValidateFunc:     validation.StringInSlice([]string{"yes", "yes-if-no-key", "no"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
			ConflictsWith:    []string{"always_allow_password_login"},
		},
		"publickey_authentication_options": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Sets public key authentication options." +
				"\nThe touch-required option causes public key authentication using a FIDO authenticator " +
				"algorithm to always require the signature to attest that a physically present user explicitly" +
				"confirmed the authentication (usually by touching the authenticator)." +
				"\nThe verify-required option requires a FIDO key signature attest that the user was verified, e.g. via a PIN.",
			ValidateFunc:     validation.StringInSlice([]string{"none", "touch-required", "verify-required"}, false),
			DiffSuppressFunc: AlwaysPresentNotUserProvided,
		},
		"strong_crypto": {
			Type:         schema.TypeBool,
			Optional:     true,
			Description:  "Use stronger encryption.",
			ExactlyOneOf: []string{"allow_none_crypto", "strong_crypto"},
		},
	}

	return &schema.Resource{
		CreateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if diags := validateIpSSHServerPasswordLogin(d); diags.HasError() {
				return diags
			}
			return DefaultSystemCreate(resSchema)(ctx, d, m)
		},
		ReadContext: DefaultSystemRead(resSchema),
		UpdateContext: func(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
			if diags := validateIpSSHServerPasswordLogin(d); diags.HasError() {
				return diags
			}
			return DefaultSystemUpdate(resSchema)(ctx, d, m)
		},
		DeleteContext: DefaultSystemDelete(resSchema),

		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},

		Schema: resSchema,
	}
}

func validateIpSSHServerPasswordLogin(d *schema.ResourceData) diag.Diagnostics {
	return checkIpSSHServerPasswordLogin(
		!d.GetRawConfig().GetAttr("always_allow_password_login").IsNull(),
		!d.GetRawConfig().GetAttr("password_authentication").IsNull(),
	)
}

// checkIpSSHServerPasswordLogin rejects the password login attribute that the router's RouterOS version
// does not take: RouterOS 7.21 replaced always-allow-password-login with password-authentication.
func checkIpSSHServerPasswordLogin(oldSet, newSet bool) diag.Diagnostics {
	if !oldSet && !newSet {
		return nil
	}

	atLeast721, err := routerOSVersionAtLeast("7.21")
	if err != nil {
		return diag.FromErr(err)
	}

	if oldSet && atLeast721 {
		return diag.Errorf("always_allow_password_login is not available in RouterOS 7.21 and newer; use " +
			"password_authentication (true = \"yes\", false = \"yes-if-no-key\")")
	}
	if newSet && !atLeast721 {
		return diag.Errorf("password_authentication requires RouterOS 7.21 or newer; use always_allow_password_login " +
			"on older RouterOS versions")
	}

	return nil
}
