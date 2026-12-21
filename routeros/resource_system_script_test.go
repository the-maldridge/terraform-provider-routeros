package routeros

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const testSystemScriptTask = "routeros_system_script.script"

func TestAccSystemScriptTest_basic(t *testing.T) {
	for _, name := range testNames {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					testSetTransportEnv(t, name)
				},
				ProviderFactories: testAccProviderFactories,
				CheckDestroy:      testCheckResourceDestroy("/system/script", "routeros_script"),
				Steps: []resource.TestStep{
					{
						Config: testAccSystemScriptConfig(),
						Check: resource.ComposeTestCheckFunc(
							testResourcePrimaryInstanceId(testSystemScriptTask),
							resource.TestCheckResourceAttr(testSystemScriptTask, "name", "my_script"),
							resource.TestCheckTypeSetElemAttr(testSystemScriptTask, "policy.*", "read"),
							resource.TestCheckTypeSetElemAttr(testSystemScriptTask, "policy.*", "write"),
							resource.TestCheckTypeSetElemAttr(testSystemScriptTask, "policy.*", "test"),
							resource.TestCheckTypeSetElemAttr(testSystemScriptTask, "policy.*", "policy"),
						),
					},
				},
			})

		})
	}
}

func testAccSystemScriptConfig() string {
	return providerConfig + `
resource "routeros_system_script" "script" {
	name   = "my_script"
	source = <<-EOF
	:log info "This is a test script created by Terraform."
	EOF
	policy = ["read", "write", "test", "policy"]
}
`
}

func TestScriptSourceEqual(t *testing.T) {
	tests := []struct {
		name string
		old  string
		new  string
		want bool
	}{
		{"identical", ":log info \"a\"\n", ":log info \"a\"\n", true},
		{"crlf vs lf", ":local a 1\r\n:log info $a\r\n", ":local a 1\n:log info $a\n", true},
		{"tab vs four spaces", ":if (true) do={\n    :log info \"a\"\n}", ":if (true) do={\n\t:log info \"a\"\n}", true},
		{"crlf and tabs", ":if (true) do={\r\n    :log info \"a\"\r\n}", ":if (true) do={\n\t:log info \"a\"\n}", true},
		{"different code", ":log info \"a\"\r\n", ":log info \"b\"\n", false},
		{"tab vs two spaces", "  :log info \"a\"", "\t:log info \"a\"", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := scriptSourceEqual(tt.old, tt.new); got != tt.want {
				t.Fatalf("scriptSourceEqual(%q, %q) = %v, want %v", tt.old, tt.new, got, tt.want)
			}
		})
	}
}
