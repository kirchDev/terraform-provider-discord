package provider

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccApplicationRoleConnectionMetadataReordered(t *testing.T) {
	const rn = "discord_application_role_connection_metadata.test"
	var records []any
	writes := 0
	server := mockProviderAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/applications/7/role-connections/metadata" {
			t.Errorf("wrong endpoint %v", r.URL)
		}
		switch r.Method {
		case "PUT":
			writes++
			records = decodeArray(r)
			switch writes {
			case 1, 2:
				if len(records) != 2 {
					t.Errorf("unexpected list: %v", records)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				level := records[0].(map[string]any)
				if level["key"] != "level" {
					t.Errorf("unexpected PUT order: %v", records)
				}
				for _, field := range []string{"name_localizations", "description_localizations"} {
					value, present := level[field]
					if !present || (writes == 1 && value == nil) || (writes == 2 && value != nil) {
						t.Errorf("PUT #%d, expected explicit localization changes, got %v", writes, level)
					}
				}
				// The PUT response and subsequent GETs use a different order.
				slices.Reverse(records)
			case 3:
				if records == nil || len(records) != 0 {
					t.Errorf("destroy must clear the list, got %v", records)
				}
			default:
				t.Errorf("unexpected extra PUT %v", records)
			}
		case "GET":
		default:
			t.Errorf("unexpected %s", r.Method)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, records)
	})
	config := func(extra string) string {
		return fmt.Sprintf(`
resource "discord_application_role_connection_metadata" "test" {
 application_id = "7"
 records = [
  {
   key = "level"
   type = 2
   name = "Level"
   description = "Level reached"
   %s
  },
  {key = "verified", type = 7, name = "Verified", description = "Email verified", name_localizations = { de = "Verifiziert" }}
 ]
}
`, extra)
	}
	first := config(`name_localizations = {de="Stufe"}
   description_localizations = {de="Erreichte Stufe"}`)
	second := config("")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: first, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "records.0.key", "level"),
				resource.TestCheckResourceAttr(rn, "records.0.name_localizations.de", "Stufe"),
				resource.TestCheckResourceAttr(rn, "records.1.key", "verified"),
			)},
			{Config: first, PlanOnly: true},
			{Config: second, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "records.0.key", "level"),
				resource.TestCheckResourceAttr(rn, "records.0.name_localizations.%", "0"),
				resource.TestCheckResourceAttr(rn, "records.1.name_localizations.de", "Verifiziert"),
			)},
			{Config: second, PlanOnly: true},
		},
	})
	server.Close()
	if writes != 3 {
		t.Fatalf("expected create, update and destroy, got %d writes", writes)
	}
}

// Keep actual drift visible when a key is removed, edited, or newly introduced.
func TestApplicationMetadataRefreshByKey(t *testing.T) {
	r := NewApplicationRoleConnectionMetadataResource()
	mockResource(t, r, lookupResponse(t, "/applications/7/role-connections/metadata", `[
  {"key":"new","name":"New","description":"New","type":3},
  {"key":"second","name":"Updated","description":"Changed","type":3},
  {"key":"first","name":"First","description":"First","type":2}
 ]`))
	prior := resourceState(t, r, `{"application_id":"7","id":"7","records":[
  {"key":"first","name":"First","description":"First","type":2},
  {"key":"removed","name":"Removed","description":"Removed","type":3},
  {"key":"second","name":"Second","description":"Second","type":3}
 ]}`)
	read := fwresource.ReadResponse{State: prior}
	r.Read(t.Context(), fwresource.ReadRequest{State: prior}, &read)
	if read.Diagnostics.HasError() {
		t.Fatal(read.Diagnostics)
	}
	var result applicationMetadataModel
	if d := read.State.Get(t.Context(), &result); d.HasError() {
		t.Fatal(d)
	}
	var records []applicationMetadataRecord
	if d := result.Records.ElementsAs(t.Context(), &records, false); d.HasError() {
		t.Fatal(d)
	}
	if len(records) != 3 || records[0].Key.ValueString() != "first" || records[1].Key.ValueString() != "second" || records[1].Name.ValueString() != "Updated" || records[2].Key.ValueString() != "new" {
		t.Fatalf("metadata drift lost: %+v", records)
	}
}
