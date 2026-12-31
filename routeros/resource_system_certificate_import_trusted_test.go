package routeros

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/go-cty/cty/msgpack"
	"github.com/hashicorp/terraform-plugin-go/tfprotov5"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// certificateImportTestClient imports a certificate as RouterOS does: it trusts the certificate unless the import has
// trusted=no, and RouterOS before 7.15 does not know that parameter.
type certificateImportTestClient struct {
	knowsTrusted bool
	row          MikrotikItem
	wasTrusted   bool
}

func (c *certificateImportTestClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }
func (c *certificateImportTestClient) GetTransport() TransportType  { return TransportREST }
func (c *certificateImportTestClient) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	switch method {
	case crudImport:
		trusted, sent := item["trusted"]
		if sent && !c.knowsTrusted {
			return errors.New("unknown parameter trusted")
		}
		if strings.HasSuffix(item["file-name"], ".key") {
			c.row["private-key"] = "true"
			return nil
		}
		c.row = MikrotikItem{".id": "*1", "name": item["name"], "common-name": "ca", "trusted": "true"}
		if sent {
			c.row["trusted"] = BoolFromMikrotikJSONStr(trusted)
		}
	case crudUpdate:
		if url.Path != "/certificate/*1" {
			return errors.New("unexpected path " + url.Path)
		}
		for name, value := range item {
			c.row[name] = BoolFromMikrotikJSONStr(value)
		}
	case crudRead:
		*result.(*[]MikrotikItem) = []MikrotikItem{c.row}
	default:
		return errors.New("unexpected request")
	}
	c.wasTrusted = c.wasTrusted || c.row["trusted"] == "true"
	return nil
}

// createCertificate plans and applies a new certificate, which must work.
func createCertificate(t *testing.T, client Client, config cty.Value) {
	t.Helper()
	if _, applyError := applyCertificate(t, client, config); applyError != "" {
		t.Fatalf("apply: %v", applyError)
	}
}

// applyCertificate plans a new certificate, which must work, and applies it. It returns the ID in the new state and the
// messages of the apply, both of which can be empty.
func applyCertificate(t *testing.T, client Client, config cty.Value) (string, string) {
	t.Helper()
	state, messages := changeCertificate(t, client, cty.NullVal(config.Type()), config)
	if state.IsNull() || state.GetAttr("id").IsNull() {
		return "", messages
	}
	return state.GetAttr("id").AsString(), messages
}

// changeCertificate plans the change from the state prior to config, which must work, and applies it. It returns the new
// state and the messages of the apply. If config is null, Terraform deletes the certificate.
func changeCertificate(t *testing.T, client Client, prior, config cty.Value) (cty.Value, string) {
	t.Helper()
	provider := NewProvider()
	provider.SetMeta(client)
	server := schema.NewGRPCProviderServer(provider)
	encode := func(value cty.Value) *tfprotov5.DynamicValue {
		raw, err := msgpack.Marshal(value, config.Type())
		if err != nil {
			t.Fatal(err)
		}
		return &tfprotov5.DynamicValue{MsgPack: raw}
	}
	const resourceType = "routeros_system_certificate"

	plan, err := server.PlanResourceChange(context.Background(), &tfprotov5.PlanResourceChangeRequest{
		TypeName: resourceType, PriorState: encode(prior), Config: encode(config), ProposedNewState: encode(config),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range plan.Diagnostics {
		t.Fatalf("plan: %v %v", d.Summary, d.Detail)
	}
	apply, err := server.ApplyResourceChange(context.Background(), &tfprotov5.ApplyResourceChangeRequest{
		TypeName: resourceType, PriorState: encode(prior), Config: encode(config), PlannedState: plan.PlannedState, PlannedPrivate: plan.PlannedPrivate,
	})
	if err != nil {
		t.Fatal(err)
	}

	var messages []string
	for _, d := range apply.Diagnostics {
		messages = append(messages, d.Summary+d.Detail)
	}
	state, err := msgpack.Unmarshal(apply.NewState.MsgPack, config.Type())
	if err != nil {
		t.Fatal(err)
	}
	return state, strings.Join(messages, "\n")
}

func TestSystemCertificateImportAppliesTrusted(t *testing.T) {
	r := ResourceSystemCertificate()
	importType := r.CoreConfigSchema().ImpliedType().AttributeType("import").ElementType()
	files := map[string]cty.Value{}
	for name, ty := range importType.AttributeTypes() {
		files[name] = cty.NullVal(ty)
	}
	files["cert_file_name"], files["key_file_name"] = cty.StringVal("ca.crt"), cty.StringVal("ca.key")

	for _, tc := range []struct {
		desc, version string
		trusted       cty.Value
		want          string
		neverTrusted  bool
	}{
		{"not set", "7.15", cty.NullVal(cty.Bool), "true", false},
		{"true", "7.15", cty.True, "true", false},
		{"false", "7.15", cty.False, "false", true},
		{"not set", "7.14.3", cty.NullVal(cty.Bool), "true", false},
		{"true", "7.14.3", cty.True, "true", false},
		{"false", "7.14.3", cty.False, "false", false},
	} {
		t.Run(tc.version+"/"+tc.desc, func(t *testing.T) {
			setTestRouterOSVersion(t, tc.version)
			config := rawConfigFor(r, map[string]cty.Value{
				"name": cty.StringVal("ca"), "common_name": cty.StringVal("ca"), "trusted": tc.trusted,
				"import": cty.SetVal([]cty.Value{cty.ObjectVal(files)}),
			})
			client := &certificateImportTestClient{knowsTrusted: tc.version == "7.15"}
			createCertificate(t, client, config)

			if got := client.row["trusted"]; got != tc.want {
				t.Errorf("after the create, the router has trusted=%s, want %s", got, tc.want)
			}
			if tc.neverTrusted && client.wasTrusted {
				t.Error("the router trusted the certificate for a moment")
			}
			if client.row["private-key"] != "true" {
				t.Error("the key is not imported")
			}
		})
	}
}
