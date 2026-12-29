package routeros

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

var testAccProvider *schema.Provider
var testAccProviderFactories map[string]func() (*schema.Provider, error)
var testNames = []string{"API", "REST"}

var reHost = regexp.MustCompile(`^(?:\S+://)?(\S+?)(?::\d+)*$`)
var reVersion = regexp.MustCompile(`\d+`)

var providerConfig = `
provider "routeros" {
	insecure = true
}
`

func init() {
	testAccProvider = Provider()
	testAccProviderFactories = map[string]func() (*schema.Provider, error){
		"routeros": func() (*schema.Provider, error) {
			return testAccProvider, nil
		},
	}
}

// setTestRouterOSVersionFromEnv takes the version from ROS_VERSION if the router has not reported one.
// Without either, only unit tests can run, so the calling acceptance test is skipped.
func setTestRouterOSVersionFromEnv(t *testing.T) {
	if RouterOSVersion == "" {
		RouterOSVersion = os.Getenv("ROS_VERSION")
	}

	if RouterOSVersion == "" && os.Getenv(resource.EnvTfAcc) == "" {
		t.Skip("Acceptance tests skipped unless env 'TF_ACC' set")
	}
}

func testCheckMinVersion(t *testing.T, version string) bool {
	// version: 6.39.1
	var current, min uint64

	setTestRouterOSVersionFromEnv(t)

	current, err := parseRouterOSVersion(RouterOSVersion)
	if err != nil {
		t.Fatal(err)
	}

	min, err = parseRouterOSVersion(version)
	if err != nil {
		t.Fatal(err)
	}

	return current >= min
}

func testCheckMaxVersion(t *testing.T, version string) bool {
	// version: 6.39.1
	var current, max uint64

	setTestRouterOSVersionFromEnv(t)

	current, err := parseRouterOSVersion(RouterOSVersion)
	if err != nil {
		t.Fatal(err)
	}

	max, err = parseRouterOSVersion(version)
	if err != nil {
		t.Fatal(err)
	}

	return current <= max
}

func TestCheckMinVersion(t *testing.T) {
	originalVersion := RouterOSVersion
	defer func() {
		RouterOSVersion = originalVersion
	}()

	type args struct {
		current string
		min     string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{"Positive #1", args{"7", "6.2.53"}, true},
		{"Positive #2", args{"7.1", "6.2.53"}, true},
		{"Positive #3", args{"7.1.35", "6.2.53"}, true},
		{"Positive #4", args{"7.1.35", "6.2"}, true},
		{"Positive #5", args{"7.1.35", "6"}, true},
		{"Positive #6", args{"7", "7"}, true},
		{"Positive #7", args{"7.1", "7.1"}, true},
		{"Positive #8", args{"7.1.53", "7.1.53"}, true},
		{"Negative #1", args{"6", "7.1.35"}, false},
		{"Negative #2", args{"6.2", "7.1.35"}, false},
		{"Negative #3", args{"6.2.53", "7.1.35"}, false},
		{"Negative #4", args{"6.2.53", "7.1"}, false},
		{"Negative #5", args{"6.2.53", "7"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RouterOSVersion = tt.args.current
			if got := testCheckMinVersion(t, tt.args.min); got != tt.want {
				t.Errorf("TestCheckMinVersion() diag got = %v, want = %v", got, tt.want)
			}
		})
	}
}

// routerAddress returns the host and port of the test router for a scheme: api, apis or https. The host comes from
// hostURL. ports has the ports of a router that does not use the standard ports, for example a virtual router with
// forwarded ports: "api=18728,apis=18729,https=18443".
func routerAddress(hostURL, ports, scheme string) (string, error) {
	port := map[string]string{"api": "8728", "apis": "8729", "https": "443"}[scheme]
	for _, entry := range strings.Split(ports, ",") {
		if ports == "" {
			break
		}
		name, value, _ := strings.Cut(strings.TrimSpace(entry), "=")
		if _, err := strconv.ParseUint(value, 10, 16); err != nil || !slices.Contains([]string{"api", "apis", "https"}, name) {
			return "", fmt.Errorf("ROS_TEST_HOST_PORTS: %q is not api, apis or https with a port, for example apis=18729", entry)
		}
		if name == scheme {
			port = value
		}
	}
	return reHost.FindStringSubmatch(hostURL)[1] + ":" + port, nil
}

func TestRouterAddress(t *testing.T) {
	const ports = "api=18728, apis=18729,https=18443"
	for _, tc := range []struct{ desc, hostURL, ports, scheme, want string }{
		{"standard API port", "https://192.0.2.1", "", "api", "192.0.2.1:8728"},
		{"standard API over TLS port", "https://192.0.2.1", "", "apis", "192.0.2.1:8729"},
		{"standard REST port", "apis://192.0.2.1:8729", "", "https", "192.0.2.1:443"},
		{"other API port", "https://127.0.0.1:18443", ports, "api", "127.0.0.1:18728"},
		{"other API over TLS port", "https://127.0.0.1:18443", ports, "apis", "127.0.0.1:18729"},
		{"other REST port", "apis://127.0.0.1:18729", ports, "https", "127.0.0.1:18443"},
		{"port of another scheme only", "https://127.0.0.1", "api=18728", "https", "127.0.0.1:443"},
		{"no scheme in the list", "https://127.0.0.1", "18728", "api", ""},
		{"unknown scheme in the list", "https://127.0.0.1", "ssh=2222", "api", ""},
		{"no port in the list", "https://127.0.0.1", "api=", "api", ""},
		{"port out of range", "https://127.0.0.1", "api=70000", "api", ""},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			got, err := routerAddress(tc.hostURL, tc.ports, tc.scheme)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Errorf("routerAddress() = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

// testRouterAddress returns the host and port of the test router from the environment.
func testRouterAddress(t *testing.T, scheme string) string {
	t.Helper()
	address, err := routerAddress(os.Getenv("ROS_HOSTURL"), os.Getenv("ROS_TEST_HOST_PORTS"), scheme)
	if err != nil {
		t.Fatal(err)
	}
	return address
}

func testSetTransportEnv(t *testing.T, testName string) {
	switch {
	case strings.Contains(testName, "API"):
		if err := os.Setenv("ROS_HOSTURL", "apis://"+testRouterAddress(t, "apis")); err != nil {
			t.Error(err)
		}
	case strings.Contains(testName, "REST"):
		if err := os.Setenv("ROS_HOSTURL", "https://"+testRouterAddress(t, "https")); err != nil {
			t.Error(err)
		}
	default:
		t.Fatal("Unsupported test name format. The test must have the suffix API or REST.")
	}

}

func testAccPreCheck(t *testing.T) {
	if os.Getenv("ROS_HOSTURL") == "" ||
		os.Getenv("ROS_USERNAME") == "" {
		t.Fatal("Environment variables (ROS_HOSTURL & ROS_USERNAME) must be set for testing")
	}

	for _, v := range Provider().ResourcesMap {
		checkResourceSchema(v.Schema, t)
	}
}

func checkResourceSchema(s map[string]*schema.Schema, t *testing.T) {
	f, ok := s[MetaResourcePath]
	if !ok {
		t.Fatalf("the schema does not contain field '%v'", MetaResourcePath)
	}
	if f.Default.(string) == "" {
		t.Fatalf("the field '%v', contains no data", MetaResourcePath)
	}
	f, ok = s[MetaId]
	if !ok {
		t.Fatalf("the schema does not contain field '%v'", MetaId)
	}
	if f.Default.(int) < 1 {
		t.Fatalf("the field '%v' is not defined", MetaId)
	}
}

func testCheckResourceDestroy(resourcePath, resourceType string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		cApi, _ := testAccProvider.Meta().(*ApiClient)
		cRest, _ := testAccProvider.Meta().(*RestClient)
		var testTransport TransportType

		switch testAccProvider.Meta().(type) {
		case *ApiClient:
			testTransport = TransportAPI
		case *RestClient:
			testTransport = TransportREST
		default:
			panic("[testCheckResourceDestroy] wrong transport type")
		}

		for _, rs := range s.RootModule().Resources {
			if rs.Type != resourceType {
				continue
			}
			id := rs.Primary.ID
			idName := IdType(Provider().ResourcesMap[resourceType].Schema[MetaId].Default.(int)).String()

			switch testTransport {
			case TransportAPI:
				cmd := []string{resourcePath + "/print", "?" + idName + "=" + id}
				// Not RunArgs, which can lose the reply. See runCommand.
				res, err := cApi.run(cmd)
				if errors.Is(err, errApiTimeout) {
					return err
				}
				if err != nil {
					return nil
				}

				if len(res.Re) > 0 {
					return fmt.Errorf("resource %v %s has been found", resourceType, id)
				}
			case TransportREST:
				// Escaping spaces!
				req, err := http.NewRequest("GET",
					fmt.Sprintf("%s/rest%s?%s=%s", cRest.HostURL, resourcePath, idName, strings.Replace(id, " ", "%20", -1)), nil)
				if err != nil {
					return err
				}
				req.Header.Set("Content-Type", "application/json")
				req.SetBasicAuth(cRest.Username, cRest.Password)

				res, err := cRest.Do(req)

				if err != nil {
					return err
				}

				if res == nil {
					return fmt.Errorf("the response body is empty")
				}

				if buf, _ := io.ReadAll(res.Body); string(buf) != "[]" {
					return fmt.Errorf("resource %v %s has been found", resourceType, id)
				}
			}

			return nil
		}

		return nil
	}
}

// testCheckResourceExists queries the MikroTik API and retrieves the matching resource parameters
func testCheckResourceExists(name string, resourcePath string, resource *MikrotikItem) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s: resource not found in terraform state", name)
		}

		id := rs.Primary.ID
		if id == "" {
			return fmt.Errorf("%s: no id is set", name)
		}

		resourceType := strings.Split(name, ".")[0]
		resourceSchema, ok := testAccProvider.ResourcesMap[resourceType]
		if !ok {
			return fmt.Errorf("%s: schema for '%s' resource not found", name, resourceType)
		}
		idType := IdType(resourceSchema.Schema[MetaId].Default.(int))

		client := testAccProvider.Meta().(Client)
		resources, err := ReadItems(&ItemId{Type: idType, Value: id}, resourcePath, client)
		if err != nil {
			return err
		}

		if len(*resources) == 0 {
			return fmt.Errorf("%s: resource not found", name)
		}

		if resource != nil {
			*resource = (*resources)[0]
		}

		return nil
	}
}
