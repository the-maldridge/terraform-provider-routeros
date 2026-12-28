package routeros

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// emptyRowTestClient answers a read with an item that holds only its ID.
type emptyRowTestClient struct{}

func (emptyRowTestClient) GetExtraParams() *ExtraParams { return &ExtraParams{} }

func (emptyRowTestClient) GetTransport() TransportType { return TransportREST }

func (emptyRowTestClient) SendRequest(_ crudMethod, _ *URL, _ MikrotikItem, result interface{}) error {
	row := MikrotikItem{".id": "*1"}
	switch r := result.(type) {
	case *[]MikrotikItem:
		*r = []MikrotikItem{row}
	case *MikrotikItem:
		*r = row
	}
	return nil
}

func TestReadClearsSetUnsetFieldsThatRouterOSLeavesOut(t *testing.T) {
	setTestRouterOSVersion(t, "7.25")
	samples := map[schema.ValueType]interface{}{
		schema.TypeBool: true, schema.TypeInt: 1, schema.TypeSet: []interface{}{"set"}, schema.TypeString: "set",
	}

	resources := 0
	for name, r := range Provider().ResourcesMap {
		fields, ok := r.Schema[MetaSetUnsetFields]
		if !ok {
			continue
		}
		resources++

		t.Run(name, func(t *testing.T) {
			d := r.TestResourceData()
			d.SetId("*1")
			for field := range loadSkipFields(fields.Default.(string)) {
				if attribute, ok := r.Schema[field]; ok {
					if err := d.Set(field, samples[attribute.Type]); err != nil {
						t.Fatalf("%v: %v", field, err)
					}
				}
			}

			if diags := r.ReadContext(context.Background(), d, emptyRowTestClient{}); diags.HasError() {
				t.Fatalf("the read failed: %v", diags)
			}
			for field := range loadSkipFields(fields.Default.(string)) {
				if _, ok := d.GetOk(field); ok {
					t.Errorf("%v = %v, want it cleared", field, d.Get(field))
				}
			}
		})
	}

	if resources == 0 {
		t.Fatal("no resource has set/unset fields")
	}
}
