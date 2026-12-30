package routeros

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
)

const testOpenVPNServerPath = "/interface/ovpn-server/server"
const testOpenVPNServerSettingsId = "interface.ovpn-server.server"

// openVPNServerTestRouter answers requests for the OpenVPN server menu with the replies and errors that RouterOS gives.
// Before RouterOS 7.17, servers holds one item without an ID, which is the settings menu.
type openVPNServerTestRouter struct {
	transport TransportType
	isList    bool
	servers   []MikrotikItem
	added     int
	setErr    error
}

func newOpenVPNServerTestRouter(t *testing.T, version string, transport TransportType, names ...string) *openVPNServerTestRouter {
	t.Helper()
	setTestRouterOSVersion(t, version)
	isList, err := routerOSVersionAtLeast("7.17")
	if err != nil {
		t.Fatal(err)
	}

	router := &openVPNServerTestRouter{transport: transport, isList: isList}
	if !isList {
		router.servers = []MikrotikItem{{"enabled": "false", "port": "1194", "protocol": "tcp", "mac-address": "FE:00:00:00:00:00"}}
	}
	for i, name := range names {
		if _, err := router.add(MikrotikItem{"name": name, "port": fmt.Sprint(1194 + i)}); err != nil {
			t.Fatal(err)
		}
	}
	return router
}

func (r *openVPNServerTestRouter) GetExtraParams() *ExtraParams { return &ExtraParams{} }
func (r *openVPNServerTestRouter) GetTransport() TransportType  { return r.transport }

func (r *openVPNServerTestRouter) SendRequest(method crudMethod, url *URL, item MikrotikItem, result interface{}) error {
	id := item[".id"]
	if r.transport == TransportREST {
		id = strings.Trim(strings.TrimPrefix(url.Path, testOpenVPNServerPath), "/")
	}

	switch method {
	case crudRead:
		r.read(url.Query, result)
		return nil
	case crudCreate:
		server, err := r.add(item)
		if err == nil && r.transport == TransportREST {
			*result.(*MikrotikItem) = maps.Clone(server)
		} else if err == nil {
			*result.(*MikrotikItem) = MikrotikItem{"ret": server[".id"]}
		}
		return err
	case crudUpdate, crudPost:
		server, err := r.set(strings.TrimSuffix(id, "set"), item)
		if err == nil && result != nil && r.transport == TransportREST {
			*result.(*MikrotikItem) = maps.Clone(server)
		}
		return err
	case crudDelete:
		if r.transport == TransportAPI {
			id = strings.TrimPrefix(url.Query[0], "=.id=")
		}
		r.servers = slices.DeleteFunc(r.servers, func(s MikrotikItem) bool { return s[".id"] == id })
		return nil
	}
	return fmt.Errorf("unexpected method %v", method)
}

func (r *openVPNServerTestRouter) read(query []string, result interface{}) {
	matches := slices.Clone(r.servers)
	for _, q := range query {
		key, value, _ := strings.Cut(strings.TrimLeft(q, "?="), "=")
		matches = slices.DeleteFunc(matches, func(s MikrotikItem) bool { return s[key] != value })
	}

	switch result := result.(type) {
	case *[]MikrotikItem:
		for _, server := range matches {
			*result = append(*result, maps.Clone(server))
		}
	case *MikrotikItem:
		if len(matches) > 0 {
			maps.Copy(*result, matches[0])
		}
	}
}

func (r *openVPNServerTestRouter) add(item MikrotikItem) (MikrotikItem, error) {
	switch {
	case !r.isList:
		return nil, errors.New("no such command")
	case item["name"] == "":
		return nil, errors.New("failure: server name cannot be empty")
	}

	r.added++
	server := MikrotikItem{
		".id": fmt.Sprintf("*%d", r.added), "disabled": "true", "inactive": "false", "port": "1194", "protocol": "tcp",
		"vrf": "main", "user-auth-method": "pap", "mac-address": fmt.Sprintf("FE:00:00:00:00:%02X", r.added),
	}
	r.servers = append(r.servers, server)
	if _, err := r.set(server[".id"], item); err != nil {
		r.servers = r.servers[:len(r.servers)-1]
		return nil, err
	}
	return server, nil
}

func (r *openVPNServerTestRouter) set(id string, item MikrotikItem) (MikrotikItem, error) {
	if r.setErr != nil {
		return nil, r.setErr
	}

	unknown := []string{"enabled"}
	if !r.isList {
		unknown = []string{"disabled", "name", "vrf", "user-auth-method", "comment", "push-routes-ipv6"}
	}
	for _, parameter := range unknown {
		if _, ok := item[parameter]; ok {
			return nil, fmt.Errorf("unknown parameter %v", parameter)
		}
	}
	if r.isList && id == "" {
		return nil, errors.New("missing =.id=")
	}

	index := slices.IndexFunc(r.servers, func(s MikrotikItem) bool { return s[".id"] == id })
	if index < 0 {
		return nil, errors.New("no such item")
	}
	server := maps.Clone(r.servers[index])
	for key, value := range item {
		server[key] = map[string]string{"yes": "true", "no": "false"}[value]
		if server[key] == "" {
			server[key] = value
		}
	}
	for i, other := range r.servers {
		switch {
		case i == index:
		case other["name"] == server["name"]:
			return nil, errors.New("failure: already have a server with this name")
		case other["protocol"] == server["protocol"] && other["port"] == server["port"] && other["vrf"] == server["vrf"]:
			return nil, errors.New("failure: already have a server with the same protocol-port-vrf combination")
		}
	}
	maps.Copy(r.servers[index], server)
	return r.servers[index], nil
}

func (r *openVPNServerTestRouter) names() []string {
	var names []string
	for _, server := range r.servers {
		names = append(names, server["name"])
	}
	return names
}

// apply plans config on top of state and applies the plan. An empty state creates the resource.
func (r *openVPNServerTestRouter) apply(t *testing.T, state *terraform.InstanceState, config map[string]cty.Value) (*terraform.InstanceState, diag.Diagnostics) {
	t.Helper()
	ctx, res := context.Background(), ResourceOpenVPNServer()
	raw := rawConfigFor(res, config)
	state.RawConfig = raw
	diff, err := res.Diff(ctx, state, terraform.NewResourceConfigShimmed(raw, res.CoreConfigSchema()), r)
	if err != nil {
		t.Fatal(err)
	}
	if diff == nil {
		t.Fatal("the plan is empty")
	}
	diff.RawConfig = raw
	return res.Apply(ctx, state, diff, r)
}

func (r *openVPNServerTestRouter) refresh(id string) (*terraform.InstanceState, diag.Diagnostics) {
	return ResourceOpenVPNServer().RefreshWithoutUpgrade(context.Background(), &terraform.InstanceState{ID: id}, r)
}

func (r *openVPNServerTestRouter) destroy(id string) (*terraform.InstanceState, diag.Diagnostics) {
	return ResourceOpenVPNServer().Apply(context.Background(), &terraform.InstanceState{ID: id}, &terraform.InstanceDiff{Destroy: true}, r)
}

// importServer imports the server and reads it, as `terraform import` does.
func (r *openVPNServerTestRouter) importServer(id string) (*terraform.InstanceState, error) {
	res := ResourceOpenVPNServer()
	d := res.TestResourceData()
	d.SetId(id)
	imported, err := res.Importer.StateContext(context.Background(), d, r)
	if err != nil {
		return nil, err
	}
	state, diags := r.refresh(imported[0].Id())
	if diags.HasError() {
		return nil, errors.New(diags[0].Summary)
	}
	return state, nil
}

func wantOpenVPNServerState(t *testing.T, state *terraform.InstanceState, diags diag.Diagnostics, id string, attributes map[string]string) {
	t.Helper()
	if len(diags) > 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	if state == nil {
		t.Fatalf("no state, want the ID %v", id)
	}
	if state.ID != id {
		t.Errorf("id = %q, want %q", state.ID, id)
	}
	for name, want := range attributes {
		if got := state.Attributes[name]; got != want {
			t.Errorf("%v = %q, want %q", name, got, want)
		}
	}
}

func wantOpenVPNServerError(t *testing.T, diags diag.Diagnostics, want string) {
	t.Helper()
	if !diags.HasError() || !strings.Contains(diags[0].Summary, want) {
		t.Fatalf("diagnostics = %v, want an error with %q", diags, want)
	}
}

// forOpenVPNServerVersions runs the test for each version over both transports.
func forOpenVPNServerVersions(t *testing.T, versions []string, test func(t *testing.T, version string, transport TransportType)) {
	for _, version := range versions {
		for name, transport := range map[string]TransportType{"API": TransportAPI, "REST": TransportREST} {
			t.Run(version+"/"+name, func(t *testing.T) { test(t, version, transport) })
		}
	}
}

var openVPNServerListVersions = []string{"7.17", "7.17.2", "7.25.3"}

func TestOpenVPNServerSettingsMenu(t *testing.T) {
	forOpenVPNServerVersions(t, []string{"7.12.2", "7.16.2"}, func(t *testing.T, version string, transport TransportType) {
		router := newOpenVPNServerTestRouter(t, version, transport)

		state, diags := router.apply(t, &terraform.InstanceState{}, map[string]cty.Value{"enabled": cty.True})
		wantOpenVPNServerState(t, state, diags, testOpenVPNServerSettingsId, map[string]string{"enabled": "true", "port": "1194"})

		state, diags = router.apply(t, state, map[string]cty.Value{"enabled": cty.False, "port": cty.NumberIntVal(1195)})
		wantOpenVPNServerState(t, state, diags, testOpenVPNServerSettingsId, map[string]string{"enabled": "false", "port": "1195"})

		state, err := router.importServer(".")
		if err != nil {
			t.Fatal(err)
		}
		wantOpenVPNServerState(t, state, nil, testOpenVPNServerSettingsId, map[string]string{"enabled": "false", "port": "1195"})

		if _, diags = router.destroy(testOpenVPNServerSettingsId); diags.HasError() || len(router.servers) != 1 {
			t.Errorf("destroy: %v, servers: %v", diags, router.servers)
		}
	})
}

func TestOpenVPNServerWithoutNameIsTheDefaultServer(t *testing.T) {
	forOpenVPNServerVersions(t, openVPNServerListVersions, func(t *testing.T, version string, transport TransportType) {
		router := newOpenVPNServerTestRouter(t, version, transport)

		state, diags := router.apply(t, &terraform.InstanceState{}, map[string]cty.Value{"enabled": cty.True})
		wantOpenVPNServerState(t, state, diags, "*1", map[string]string{"name": "ovpn-server1", "enabled": "true"})
		if router.servers[0]["disabled"] != "false" {
			t.Errorf("the server is disabled: %v", router.servers[0])
		}

		state, diags = router.apply(t, state, map[string]cty.Value{"enabled": cty.False, "port": cty.NumberIntVal(1195)})
		wantOpenVPNServerState(t, state, diags, "*1", map[string]string{"name": "ovpn-server1", "enabled": "false", "port": "1195"})
		if server := router.servers[0]; server["disabled"] != "true" || server["port"] != "1195" {
			t.Errorf("the server did not change: %v", server)
		}
	})
}

func TestOpenVPNServerWithoutNameTakesOverTheDefaultServer(t *testing.T) {
	forOpenVPNServerVersions(t, openVPNServerListVersions, func(t *testing.T, version string, transport TransportType) {
		router := newOpenVPNServerTestRouter(t, version, transport, "other", "ovpn-server1")

		state, diags := router.apply(t, &terraform.InstanceState{}, map[string]cty.Value{"enabled": cty.True, "port": cty.NumberIntVal(1300)})

		wantOpenVPNServerState(t, state, diags, "*2", map[string]string{
			"name": "ovpn-server1", "enabled": "true", "port": "1300", "mac_address": "FE:00:00:00:00:02", "vrf": "main",
		})
		if len(router.servers) != 2 || router.servers[0]["port"] != "1194" {
			t.Errorf("servers: %v", router.servers)
		}
	})
}

// Terraform marks a resource as tainted if its create fails with an ID, and the next apply removes the server that was on
// the router before.
func TestOpenVPNServerFailedTakeOverLeavesNoState(t *testing.T) {
	forOpenVPNServerVersions(t, openVPNServerListVersions, func(t *testing.T, version string, transport TransportType) {
		router := newOpenVPNServerTestRouter(t, version, transport, "ovpn-server1")
		router.setErr = errors.New("input does not match any value of certificate")

		state, diags := router.apply(t, &terraform.InstanceState{}, map[string]cty.Value{"certificate": cty.StringVal("none such")})

		wantOpenVPNServerError(t, diags, "input does not match any value of certificate")
		if state != nil {
			t.Errorf("state = %v, want none", state)
		}
	})
}

func TestOpenVPNServerWithName(t *testing.T) {
	forOpenVPNServerVersions(t, openVPNServerListVersions, func(t *testing.T, version string, transport TransportType) {
		router := newOpenVPNServerTestRouter(t, version, transport, "ovpn-server1")
		config := map[string]cty.Value{
			"name": cty.StringVal("second"), "vrf": cty.StringVal("vrf1"), "user_auth_method": cty.StringVal("mschap2"),
			"comment": cty.StringVal("text"),
		}

		state, diags := router.apply(t, &terraform.InstanceState{}, config)
		wantOpenVPNServerState(t, state, diags, "*2", map[string]string{
			"name": "second", "vrf": "vrf1", "user_auth_method": "mschap2", "comment": "text", "enabled": "false", "inactive": "false",
		})

		config["name"] = cty.StringVal("renamed")
		state, diags = router.apply(t, state, config)
		wantOpenVPNServerState(t, state, diags, "*2", map[string]string{"name": "renamed"})
		if want := []string{"ovpn-server1", "renamed"}; !slices.Equal(router.names(), want) {
			t.Errorf("servers = %v, want %v", router.names(), want)
		}

		_, diags = router.apply(t, &terraform.InstanceState{}, config)
		wantOpenVPNServerError(t, diags, "already have a server with this name")
	})
}

func TestOpenVPNServerReadsAnOldState(t *testing.T) {
	for _, tc := range []struct {
		desc    string
		servers []string
		wantId  string
	}{
		{"the default server", []string{"ovpn-server1"}, "*1"},
		{"the default server is not the first", []string{"a", "ovpn-server1", "b"}, "*2"},
		{"the only server", []string{"a"}, "*1"},
		{"no server", nil, ""},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			forOpenVPNServerVersions(t, openVPNServerListVersions, func(t *testing.T, version string, transport TransportType) {
				router := newOpenVPNServerTestRouter(t, version, transport, tc.servers...)

				state, diags := router.refresh(testOpenVPNServerSettingsId)

				if tc.wantId == "" {
					if state != nil || len(diags) > 0 {
						t.Errorf("state = %v, diagnostics = %v, want the resource removed from the state", state, diags)
					}
					return
				}
				wantOpenVPNServerState(t, state, diags, tc.wantId, map[string]string{"enabled": "false"})
			})
		})
	}
}

func TestOpenVPNServerOldStateNeedsAnImportWhenTheServerIsNotClear(t *testing.T) {
	forOpenVPNServerVersions(t, openVPNServerListVersions, func(t *testing.T, version string, transport TransportType) {
		router := newOpenVPNServerTestRouter(t, version, transport, "a", "b")

		_, diags := router.refresh(testOpenVPNServerSettingsId)
		wantOpenVPNServerError(t, diags, "terraform import")

		_, diags = router.destroy(testOpenVPNServerSettingsId)
		wantOpenVPNServerError(t, diags, "terraform import")
		if len(router.servers) != 2 {
			t.Errorf("servers = %v, want both", router.names())
		}
	})
}

// `terraform apply -refresh=false` does not read first, so an update or a delete can get the old ID.
func TestOpenVPNServerChangesAnOldState(t *testing.T) {
	forOpenVPNServerVersions(t, openVPNServerListVersions, func(t *testing.T, version string, transport TransportType) {
		router := newOpenVPNServerTestRouter(t, version, transport, "a", "ovpn-server1")
		oldState := &terraform.InstanceState{ID: testOpenVPNServerSettingsId, Attributes: map[string]string{"port": "1195"}}

		state, diags := router.apply(t, oldState, map[string]cty.Value{"port": cty.NumberIntVal(1300)})
		wantOpenVPNServerState(t, state, diags, "*2", map[string]string{"port": "1300"})

		if _, diags = router.destroy(testOpenVPNServerSettingsId); len(diags) > 0 || !slices.Equal(router.names(), []string{"a"}) {
			t.Errorf("destroy: %v, servers = %v, want only a", diags, router.names())
		}
	})
}

func TestOpenVPNServerDestroyRemovesOnlyItsServer(t *testing.T) {
	forOpenVPNServerVersions(t, openVPNServerListVersions, func(t *testing.T, version string, transport TransportType) {
		router := newOpenVPNServerTestRouter(t, version, transport, "ovpn-server1", "second")

		if _, diags := router.destroy("*2"); len(diags) > 0 || !slices.Equal(router.names(), []string{"ovpn-server1"}) {
			t.Errorf("destroy: %v, servers = %v, want only ovpn-server1", diags, router.names())
		}
	})
}

func TestOpenVPNServerImport(t *testing.T) {
	for _, tc := range []struct {
		desc, id string
		servers  []string
		wantId   string
		wantErr  string
	}{
		{"dot, the default server", ".", []string{"a", "ovpn-server1"}, "*2", ""},
		{"dot, the only server", ".", []string{"a"}, "*1", ""},
		{"dot, no clear server", ".", []string{"a", "b"}, "", "terraform import"},
		{"dot, no server", ".", nil, "", ""},
		{"ID", "*2", []string{"a", "b"}, "*2", ""},
		{"name", "b", []string{"a", "b"}, "*2", ""},
		{"field", "port=1195", []string{"a", "b"}, "*2", ""},
		{"unknown name", "c", []string{"a", "b"}, "", "resource not found"},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			forOpenVPNServerVersions(t, openVPNServerListVersions, func(t *testing.T, version string, transport TransportType) {
				router := newOpenVPNServerTestRouter(t, version, transport, tc.servers...)

				state, err := router.importServer(tc.id)

				switch {
				case tc.wantErr != "":
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Errorf("error = %v, want %q", err, tc.wantErr)
					}
				case err != nil:
					t.Error(err)
				case tc.wantId == "":
					// Terraform then reports "Cannot import non-existent remote object".
					if state != nil {
						t.Errorf("state = %v, want none", state)
					}
				default:
					wantOpenVPNServerState(t, state, nil, tc.wantId, nil)
				}
			})
		})
	}
}

func TestOpenVPNServerNeedsTheRouterOSVersion(t *testing.T) {
	router := newOpenVPNServerTestRouter(t, "7.25", TransportREST)
	setTestRouterOSVersion(t, "")
	res := ResourceOpenVPNServer()
	d := res.TestResourceData()
	d.SetId(".")

	for name, run := range map[string]func(context.Context, *schema.ResourceData, interface{}) diag.Diagnostics{
		"create": res.CreateContext, "read": res.ReadContext, "update": res.UpdateContext, "delete": res.DeleteContext,
	} {
		t.Run(name, func(t *testing.T) {
			wantOpenVPNServerError(t, run(context.Background(), d, router), "RouterOS version is not set")
		})
	}
	if _, err := res.Importer.StateContext(context.Background(), d, router); err == nil {
		t.Error("the import does not fail")
	}
}
