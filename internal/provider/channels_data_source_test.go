package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func TestChannelInventoryInvalidType(t *testing.T) {
	const invalid = "missing or invalid channel type in Discord response"
	var schema datasource.SchemaResponse
	NewChannelsDataSource().Schema(t.Context(), datasource.SchemaRequest{}, &schema)
	typ := schema.Schema.Type().TerraformType(t.Context())
	config := protocolValue(`{"server_id":"7"}`)
	initial, err := config.Unmarshal(typ)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, item, want string }{
		{"missing type", `{"id":"9","name":"private-title"}`, invalid},
		{"null type", `{"id":"9","name":"private-title","type":null}`, invalid},
		{"negative type", `{"id":"9","name":"private-title","type":-2}`, invalid},
		{"null channel", `null`, "missing or invalid channel ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := `[{"id":"8","type":0},` + tc.item + `,{"id":"6","type":2}]`
			server := providerProtocol(t, lookupResponse(t, "/guilds/7/channels", reply))
			out, err := server.ReadDataSource(t.Context(), &tfprotov6.ReadDataSourceRequest{TypeName: "discord_channels", Config: config})
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Diagnostics) != 1 {
				t.Errorf("expected a single error %q, got %d diagnostics", tc.want, len(out.Diagnostics))
			} else if d := out.Diagnostics[0]; d.Severity != tfprotov6.DiagnosticSeverityError || d.Summary != "Unable to read discord_channels" || d.Detail != tc.want {
				t.Errorf("expected error %q, got %+v", tc.want, d)
			}
			state, err := out.State.Unmarshal(typ)
			if err != nil || !state.Equal(initial) {
				t.Fatal("invalid inventory must leave state unchanged", err)
			}
		})
	}
	readDataSource(t, NewChannelsDataSource(), `{"server_id":"7"}`, lookupResponse(t, "/guilds/7/channels", `[{"id":"9","type":"0"}]`), "decoding GET /guilds/7/channels response: json: cannot unmarshal string")
}

func TestChannelInventoryTypes(t *testing.T) {
	const config = `{"server_id":"7"}`
	const route = "/guilds/7/channels"
	const reply = `[{"id":"8","type":0},{"id":"9","type":99,"guild_id":"5"},{"id":"6","type":2,"guild_id":null}]`
	data := readDataSource(t, NewChannelsDataSource(), config, lookupResponse(t, route, reply), "")
	if n := len(data["channels"].(types.List).Elements()); n != 3 {
		t.Fatalf("got %d channels, want 3", n)
	}
	for i, want := range []struct {
		id, guild string
		kind      int64
	}{{"8", "7", 0}, {"9", "5", 99}, {"6", "7", 2}} {
		row := lookupRow(t, data, "channels", i)
		if !row["id"].Equal(types.StringValue(want.id)) || !row["server_id"].Equal(types.StringValue(want.guild)) || !row["type"].Equal(types.Int64Value(want.kind)) {
			t.Errorf("channel %d: got id=%v server_id=%v type=%v, want %+v", i, row["id"], row["server_id"], row["type"], want)
		}
	}
	empty := readDataSource(t, NewChannelsDataSource(), config, lookupResponse(t, route, "[]"), "")["channels"].(types.List)
	if !known(empty) || len(empty.Elements()) != 0 {
		t.Fatalf("expected an empty channel list, got %v", empty)
	}
}
