package routeros

import (
	"context"
	"maps"
	"slices"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// notSet is the default of a setting that a new item does not have. The setting must be in MetaSetUnsetFields.
var notSet = struct{}{}

// versionDefaults has the defaults of RouterOS for the settings of a resource, from the oldest version to the newest.
// The entry of a version has only the settings that are different from the version before it:
//   - A new setting, or a setting with a new default, has its default.
//   - A setting that RouterOS removed has the value nil.
type versionDefaults []versionDefaultsEntry

type versionDefaultsEntry struct {
	since  string // Empty for the settings of all versions.
	values map[string]interface{}
}

// current returns the defaults for the version of the router.
func (v versionDefaults) current() (map[string]interface{}, error) {
	defaults := map[string]interface{}{}
	for _, entry := range v {
		if entry.since != "" {
			reached, err := routerOSVersionAtLeast(entry.since)
			if err != nil {
				return nil, err
			}
			if !reached {
				break
			}
		}
		maps.Copy(defaults, entry.values)
	}
	maps.DeleteFunc(defaults, func(_ string, value interface{}) bool { return value == nil })
	return defaults, nil
}

// planDefaults shows the change of each setting that is not in the configuration to the default of RouterOS. It shows
// the default notSet as "known after apply", because the plugin SDK cannot plan an empty value for a computed attribute.
// The settings in keep stay as they are on the router.
func planDefaults(v versionDefaults, keep ...string) schema.CustomizeDiffFunc {
	return func(_ context.Context, d *schema.ResourceDiff, m interface{}) error {
		if _, connected := m.(Client); !connected || d.Id() == "" {
			return nil
		}
		defaults, err := v.current()
		if err != nil {
			return err
		}
		for name, value := range defaults {
			if slices.Contains(keep, name) || !d.GetRawConfig().GetAttr(name).IsNull() {
				continue
			}
			// The router did not return the setting, or the read cleared it.
			if d.GetRawState().GetAttr(name).IsNull() || d.Get(name) == "" {
				continue
			}
			if value == notSet {
				if _, isSet := d.GetOk(name); isSet {
					err = d.SetNewComputed(name)
				}
			} else if d.Get(name) != value {
				err = d.SetNew(name, value)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
}

// unknownInPlan reports if the plan of an update shows an attribute as "known after apply". A resource can use a schema
// with other fields than the plan.
func unknownInPlan(d *schema.ResourceData, name string) bool {
	plan := d.GetRawPlan()
	return !d.IsNewResource() && !plan.IsNull() && plan.Type().HasAttribute(name) && !plan.GetAttr(name).IsKnown()
}

// ifConfigured limits TimeEqual or HexEqual to the settings in the configuration, for a resource with planDefaults.
// Without it, they hide each change of a setting that is not in the configuration, also the change to the default.
func ifConfigured(equal schema.SchemaDiffSuppressFunc) schema.SchemaDiffSuppressFunc {
	return func(k, old, new string, d *schema.ResourceData) bool {
		return !d.GetRawConfig().GetAttr(k).IsNull() && equal(k, old, new, d)
	}
}

// withVersionDefault returns a copy of a property that other resources also use, for a resource with planDefaults.
func withVersionDefault(property *schema.Schema) *schema.Schema {
	attribute := *property
	attribute.Computed = true
	attribute.DiffSuppressFunc = nil
	return &attribute
}
