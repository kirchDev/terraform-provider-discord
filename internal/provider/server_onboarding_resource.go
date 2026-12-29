package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

// --- Guild onboarding (a singleton). The whole object — enabled, mode,
// default_channel_ids and the prompts → options tree — round-trips through
// GET/PUT /guilds/{server_id}/onboarding. Prompts are modelled as structured
// nested attributes so drift is detected and imports are complete. Discord
// allows partial PUTs but does not document the effect of omitting a field.
// Send all four fields and preserve unconfigured collections. ---

var (
	_ resource.Resource                = (*serverOnboardingResource)(nil)
	_ resource.ResourceWithConfigure   = (*serverOnboardingResource)(nil)
	_ resource.ResourceWithImportState = (*serverOnboardingResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*serverOnboardingResource)(nil)
)

// NewServerOnboardingResource returns a new discord_server_onboarding resource.
func NewServerOnboardingResource() resource.Resource {
	return &serverOnboardingResource{}
}

type serverOnboardingResource struct {
	client *client.Client
}

// --- wire (Discord REST shapes) ---

// onboardingEmojiWire is Discord's partial emoji object as returned on a read
// (`{id, name}`); on a write the fields are flattened to emoji_id / emoji_name.
type onboardingEmojiWire struct {
	Animated bool    `json:"animated"`
	ID       *string `json:"id"`
	Name     *string `json:"name"`
}

type onboardingOptionWire struct {
	ID          string               `json:"id"`
	Title       string               `json:"title"`
	Description *string              `json:"description"`
	Emoji       *onboardingEmojiWire `json:"emoji"`
	ChannelIDs  []string             `json:"channel_ids"`
	RoleIDs     []string             `json:"role_ids"`
}

type onboardingPromptWire struct {
	ID           string                 `json:"id"`
	Type         int64                  `json:"type"`
	Title        string                 `json:"title"`
	SingleSelect bool                   `json:"single_select"`
	Required     bool                   `json:"required"`
	InOnboarding bool                   `json:"in_onboarding"`
	Options      []onboardingOptionWire `json:"options"`
}

type onboardingWire struct {
	Enabled           bool                   `json:"enabled"`
	Mode              int64                  `json:"mode"`
	DefaultChannelIDs []string               `json:"default_channel_ids"`
	Prompts           []onboardingPromptWire `json:"prompts"`
}

// --- model (tfsdk) ---

type onboardingOptionModel struct {
	EmojiAnimated types.Bool   `tfsdk:"emoji_animated"`
	Key           types.String `tfsdk:"key"`
	ID            types.String `tfsdk:"id"`
	Title         types.String `tfsdk:"title"`
	Description   types.String `tfsdk:"description"`
	EmojiID       types.String `tfsdk:"emoji_id"`
	EmojiName     types.String `tfsdk:"emoji_name"`
	ChannelIDs    types.Set    `tfsdk:"channel_ids"`
	RoleIDs       types.Set    `tfsdk:"role_ids"`
}

type onboardingPromptModel struct {
	Key          types.String `tfsdk:"key"`
	ID           types.String `tfsdk:"id"`
	Type         types.Int64  `tfsdk:"type"`
	Title        types.String `tfsdk:"title"`
	SingleSelect types.Bool   `tfsdk:"single_select"`
	Required     types.Bool   `tfsdk:"required"`
	InOnboarding types.Bool   `tfsdk:"in_onboarding"`
	Options      types.List   `tfsdk:"options"`
}

var onboardingOptionAttrTypes = map[string]attr.Type{
	"key":            types.StringType,
	"id":             types.StringType,
	"title":          types.StringType,
	"description":    types.StringType,
	"emoji_animated": types.BoolType,
	"emoji_id":       types.StringType,
	"emoji_name":     types.StringType,
	"channel_ids":    types.SetType{ElemType: types.StringType},
	"role_ids":       types.SetType{ElemType: types.StringType},
}

var onboardingPromptAttrTypes = map[string]attr.Type{
	"key":           types.StringType,
	"id":            types.StringType,
	"type":          types.Int64Type,
	"title":         types.StringType,
	"single_select": types.BoolType,
	"required":      types.BoolType,
	"in_onboarding": types.BoolType,
	"options":       types.ListType{ElemType: types.ObjectType{AttrTypes: onboardingOptionAttrTypes}},
}

type serverOnboardingResourceModel struct {
	ServerID          types.String `tfsdk:"server_id"`
	Enabled           types.Bool   `tfsdk:"enabled"`
	Mode              types.Int64  `tfsdk:"mode"`
	DefaultChannelIDs types.Set    `tfsdk:"default_channel_ids"`
	Prompts           types.List   `tfsdk:"prompts"`
}

func (r *serverOnboardingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_onboarding"
}

func (r *serverOnboardingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	// The id is Computed with no UseStateForUnknown: that modifier matches prior
	// state by list index, which is exactly what corrupts an id on an insert.
	// The `prompts` plan modifier resolves it from `key` instead.
	snowflakeID := func(noun string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: "Snowflake ID of the " + noun + ", assigned by Discord.",
			Computed:            true,
		}
	}
	stableKeyAttr := func(noun string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: "Stable, non-empty key identifying this " + noun + " across applies. " +
				"It is never sent to Discord — it is what lets the provider keep the id Discord assigned " +
				"when the " + noun + " is renamed, reordered, or has siblings inserted around it. " +
				"Changing a custom key retires that " + noun + " and creates a new one with a fresh id.",
			Required: true,
		}
	}
	optComputedStrSet := func(desc string) schema.SetAttribute {
		return schema.SetAttribute{MarkdownDescription: desc, ElementType: types.StringType, Optional: true, Computed: true}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages Community guild onboarding. Requires `MANAGE_GUILD` and `MANAGE_ROLES`. Discord checks the required number of default and writable channels when enabling onboarding. " +
			"The `prompts` tree, `enabled`, `mode` and `default_channel_ids` are all refreshed from the API so drift is detected.\n\n" +
			"If the guild already has prompts and this resource is absent from state, you must import it by guild ID before configuring a non-empty `prompts` list. Changes to either collection since refresh require a new plan.\n\n" +
			"**Adding keys after import or upgrading an unkeyed state** — Apply only the keys first, keeping the existing order and titles. " +
			"Initial matching can depend on position and title. Changing the list at the same time can cause an error or assign new IDs. " +
			"For entries that share a title, use the imported IDs as keys until their titles are distinct.\n\n" +
			"Use stable, known keys to keep existing IDs visible in the plan. An unknown key, an unknown list or a title needed for initial matching can defer the affected IDs and identity checks until apply.\n\n" +
			"If an older refresh saved duplicate prompt or option keys in state, the provider stops to protect existing IDs. " + onboardingStateRecovery,
		Attributes: map[string]schema.Attribute{
			"server_id": schema.StringAttribute{
				MarkdownDescription: "Snowflake ID of the guild.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether onboarding is enabled.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"mode": schema.Int64Attribute{
				MarkdownDescription: "Onboarding mode (`0` default, `1` advanced).",
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(0),
				Validators:          []validator.Int64{int64OneOf(0, 1)},
			},
			"default_channel_ids": schema.SetAttribute{
				MarkdownDescription: "Channel IDs members are opted into by default. Omit this attribute or set it to `null` to keep the current IDs. Set `[]` to clear them when onboarding constraints allow it.",
				ElementType:         types.StringType,
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseNonNullStateForUnknown()},
			},
			"prompts": schema.ListNestedAttribute{
				MarkdownDescription: "Ordered onboarding prompts shown to new members. Each prompt carries a caller-chosen `key` that identifies it across applies. Omit this attribute or set it to `null` to keep the current prompts and options. Set `[]` to clear them. A wholly unknown prompt or option such as `prompts = [terraform_data.x.output]` can trigger `Missing Configuration for Required Attribute` during planning. Write each object in HCL and use expressions for its fields, e.g. `prompts = [{ key = \"interests\", type = 0, title = \"Interests\", options = terraform_data.x.output.options }]`.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.List{uniqueNestedKey("prompt")},
				PlanModifiers:       []planmodifier.List{onboardingIdentity(), listplanmodifier.UseNonNullStateForUnknown()},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"key":           stableKeyAttr("prompt"),
						"id":            snowflakeID("prompt"),
						"type":          schema.Int64Attribute{MarkdownDescription: "Prompt type (`0` multiple choice, `1` dropdown).", Required: true, Validators: []validator.Int64{int64OneOf(0, 1)}},
						"title":         schema.StringAttribute{MarkdownDescription: "Prompt title.", Required: true},
						"single_select": schema.BoolAttribute{MarkdownDescription: "Whether only a single option may be selected.", Optional: true, Computed: true},
						"required":      schema.BoolAttribute{MarkdownDescription: "Whether the prompt must be answered to finish onboarding.", Optional: true, Computed: true},
						"in_onboarding": schema.BoolAttribute{MarkdownDescription: "Whether the prompt appears in the onboarding flow (vs. only in Channels & Roles).", Optional: true, Computed: true},
						"options": schema.ListNestedAttribute{
							MarkdownDescription: "Selectable options for the prompt. Each option carries a caller-chosen `key` that identifies it across applies.",
							Required:            true,
							Validators:          []validator.List{uniqueNestedKey("option")},
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"key":            stableKeyAttr("option"),
									"id":             snowflakeID("option"),
									"title":          schema.StringAttribute{MarkdownDescription: "Option title.", Required: true},
									"description":    schema.StringAttribute{MarkdownDescription: "Option description.", Optional: true},
									"emoji_animated": schema.BoolAttribute{MarkdownDescription: "Whether the custom emoji is animated.", Optional: true, Computed: true},
									"emoji_id":       schema.StringAttribute{MarkdownDescription: "Snowflake ID of a custom emoji shown next to the option.", Optional: true},
									"emoji_name":     schema.StringAttribute{MarkdownDescription: "Unicode emoji (or the name of a custom emoji) shown next to the option.", Optional: true},
									"channel_ids":    optComputedStrSet("Channel ids a member is opted into when selecting this option."),
									"role_ids":       optComputedStrSet("Role ids granted when selecting this option."),
								},
							},
						},
					},
				},
			},
		},
	}
}

func (r *serverOnboardingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (r *serverOnboardingResource) onboardingPath(m *serverOnboardingResourceModel) string {
	return "/guilds/" + m.ServerID.ValueString() + "/onboarding"
}

// boolOrDefault returns the bool value, or def when it is null/unknown — used for
// the prompt flags, which are Optional+Computed and thus unknown on create.
func boolOrDefault(v types.Bool, def bool) bool {
	if v.IsNull() || v.IsUnknown() {
		return def
	}
	return v.ValueBool()
}

// nullIfEmpty maps a nil or empty-string API value to a null attribute, so an
// unset optional (description / emoji) stays null instead of "" and doesn't trip
// the post-apply consistency check.
func nullIfEmpty(p *string) types.String {
	if p == nil || *p == "" {
		return types.StringNull()
	}
	return types.StringValue(*p)
}

// A saved plan (or a plan made with -refresh=false) may predate a Discord
// edit. A full PUT would silently undo that edit, even if a different field
// was the only planned change. Check both collections before writing.
func (r *serverOnboardingResource) apply(ctx context.Context, config tfsdk.Config, m, prior *serverOnboardingResourceModel) error {
	var cfg serverOnboardingResourceModel
	if !config.Raw.IsFullyKnown() || config.Get(ctx, &cfg).HasError() {
		return fmt.Errorf("onboarding configuration is not fully known. Resolve the inputs and create a new plan")
	}
	live := serverOnboardingResourceModel{ServerID: m.ServerID}
	if prior != nil {
		live.Prompts = prior.Prompts
	}
	if err := r.readInto(ctx, &live); err != nil {
		return fmt.Errorf("cannot verify current onboarding before PUT: %w", err)
	}
	if prior != nil {
		if !live.Prompts.Equal(prior.Prompts) || !live.DefaultChannelIDs.Equal(prior.DefaultChannelIDs) {
			return fmt.Errorf("the Discord onboarding prompts or default_channel_ids changed since the last refresh. No update was sent. Create a new plan with refresh enabled and review the changes")
		}
	} else if len(live.Prompts.Elements()) > 0 && len(cfg.Prompts.Elements()) > 0 {
		return fmt.Errorf("the Discord guild already has onboarding prompts. Import the resource by server_id before assigning prompt keys to preserve the existing prompt and option IDs")
	}
	if cfg.Prompts.IsNull() {
		m.Prompts = live.Prompts
	}
	if cfg.DefaultChannelIDs.IsNull() {
		m.DefaultChannelIDs = live.DefaultChannelIDs
	}
	if !known(m.Enabled) || !known(m.Mode) {
		return fmt.Errorf("the onboarding plan is incomplete. Create a new plan with refresh enabled")
	}
	body := map[string]any{
		"enabled": m.Enabled.ValueBool(),
		"mode":    m.Mode.ValueInt64(),
	}
	if ids, ok, err := strSet(ctx, m.DefaultChannelIDs); err != nil {
		return err
	} else if ok {
		body["default_channel_ids"] = ids
	} else {
		return fmt.Errorf("missing planned default_channel_ids")
	}
	prompts, err := r.promptsBody(ctx, m)
	if err != nil {
		return err
	}
	body["prompts"] = prompts
	return r.client.Write(ctx, "PUT", r.onboardingPath(m), body, nil)
}

// promptsBody marshals the prompts tree into Discord's write shape. Prompts and
// options without an id (new, server-assigned) get a placeholder id so the PUT
// is accepted; Discord replaces it with a real snowflake, read back in Read.
func (r *serverOnboardingResource) promptsBody(ctx context.Context, m *serverOnboardingResourceModel) ([]map[string]any, error) {
	if m.Prompts.IsNull() || m.Prompts.IsUnknown() {
		return nil, fmt.Errorf("missing planned prompts")
	}
	var prompts []onboardingPromptModel
	if d := m.Prompts.ElementsAs(ctx, &prompts, false); d.HasError() {
		return nil, fmt.Errorf("reading prompts")
	}

	placeholder := 0
	nextID := func(id types.String) string {
		if !id.IsNull() && !id.IsUnknown() && id.ValueString() != "" {
			return id.ValueString()
		}
		placeholder++
		return strconv.Itoa(placeholder)
	}

	out := make([]map[string]any, 0, len(prompts))
	for _, p := range prompts {
		var options []onboardingOptionModel
		if d := p.Options.ElementsAs(ctx, &options, false); d.HasError() {
			return nil, fmt.Errorf("reading prompt options")
		}
		optOut := make([]map[string]any, 0, len(options))
		for _, o := range options {
			entry := map[string]any{
				"id":    nextID(o.ID),
				"title": o.Title.ValueString(),
			}
			if v := o.Description; !v.IsNull() && !v.IsUnknown() {
				entry["description"] = v.ValueString()
			}
			if v := o.EmojiID; !v.IsNull() && !v.IsUnknown() {
				entry["emoji_id"] = v.ValueString()
				if known(o.EmojiAnimated) {
					entry["emoji_animated"] = o.EmojiAnimated.ValueBool()
				}
			}
			if v := o.EmojiName; !v.IsNull() && !v.IsUnknown() {
				entry["emoji_name"] = v.ValueString()
			}
			if ids, ok, err := strSet(ctx, o.ChannelIDs); err != nil {
				return nil, err
			} else if ok {
				entry["channel_ids"] = ids
			} else {
				entry["channel_ids"] = []string{}
			}
			if ids, ok, err := strSet(ctx, o.RoleIDs); err != nil {
				return nil, err
			} else if ok {
				entry["role_ids"] = ids
			} else {
				entry["role_ids"] = []string{}
			}
			optOut = append(optOut, entry)
		}
		out = append(out, map[string]any{
			"id":            nextID(p.ID),
			"type":          p.Type.ValueInt64(),
			"title":         p.Title.ValueString(),
			"single_select": boolOrDefault(p.SingleSelect, false),
			"required":      boolOrDefault(p.Required, false),
			"in_onboarding": boolOrDefault(p.InOnboarding, true),
			"options":       optOut,
		})
	}
	return out, nil
}

func (r *serverOnboardingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serverOnboardingResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, req.Config, &plan, nil); err != nil {
		resp.Diagnostics.AddError("Unable to set Discord onboarding", err.Error())
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read onboarding after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverOnboardingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverOnboardingResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if notFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Discord onboarding", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *serverOnboardingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior serverOnboardingResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, req.Config, &plan, &prior); err != nil {
		resp.Diagnostics.AddError("Unable to update Discord onboarding", err.Error())
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read onboarding after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// The framework skips attribute plan modifiers on destroy.
func (r *serverOnboardingResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		checkOnboardingRemoval(ctx, req.State, &resp.Diagnostics)
	}
}

// Discord onboarding cannot be deleted. Forget only an unambiguous binding.
func (r *serverOnboardingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	checkOnboardingRemoval(ctx, req.State, &resp.Diagnostics)
}

func checkOnboardingRemoval(ctx context.Context, state tfsdk.State, diags *diag.Diagnostics) {
	if state.Raw.IsNull() {
		return
	}
	var prompts types.List
	diags.Append(state.GetAttribute(ctx, path.Root("prompts"), &prompts)...)
	if diags.HasError() {
		return
	}
	if _, err := onboardingPrior(ctx, prompts); err != nil {
		diags.AddError("Unable to remove onboarding from state", err.Error())
	}
}

// ImportState accepts the guild id (the singleton key); Read then fully populates
// the prompts tree so an imported onboarding plans clean.
func (r *serverOnboardingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), req.ID)...)
}

// Unlike the read-only data source, the resource writes a complete copy
// back. Distinguish missing fields from legitimate false and zero values.
type onboardingReadPrompt struct {
	ID           string                 `json:"id"`
	Type         *int64                 `json:"type"`
	Title        string                 `json:"title"`
	SingleSelect *bool                  `json:"single_select"`
	Required     *bool                  `json:"required"`
	InOnboarding *bool                  `json:"in_onboarding"`
	Options      []onboardingOptionWire `json:"options"`
}

// readInto refreshes the full onboarding object (scalars and the prompts tree).
func (r *serverOnboardingResource) readInto(ctx context.Context, m *serverOnboardingResourceModel) error {
	// Discord does not store keys. Reject ambiguous local bindings even
	// before a GET that could otherwise return 404 and drop this state.
	prior, err := onboardingPrior(ctx, m.Prompts)
	if err != nil {
		return err
	}
	var a struct {
		GuildID           string                 `json:"guild_id"`
		Enabled           *bool                  `json:"enabled"`
		Mode              *int64                 `json:"mode"`
		DefaultChannelIDs []string               `json:"default_channel_ids"`
		Prompts           []onboardingReadPrompt `json:"prompts"`
	}
	if err := r.client.Get(ctx, r.onboardingPath(m), &a); err != nil {
		return err
	}
	if a.GuildID != m.ServerID.ValueString() || a.Enabled == nil || a.Mode == nil ||
		a.Prompts == nil || a.DefaultChannelIDs == nil || !validSnowflakes(a.DefaultChannelIDs...) {
		return fmt.Errorf("the onboarding response from Discord is incomplete or has a different guild_id. Check the guild and refresh before applying")
	}
	m.Enabled = types.BoolValue(*a.Enabled)
	m.Mode = types.Int64Value(*a.Mode)
	set, hasErr := setOfStrings(ctx, a.DefaultChannelIDs)
	if hasErr {
		return fmt.Errorf("building default_channel_ids state")
	}
	m.DefaultChannelIDs = set

	prompts, err := onboardingPromptsToState(ctx, a.Prompts, prior)
	if err != nil {
		return err
	}
	m.Prompts = prompts
	return nil
}

func onboardingPromptsToState(ctx context.Context, wire []onboardingReadPrompt, prior []onboardingPromptModel) (types.List, error) {
	promptType := types.ObjectType{AttrTypes: onboardingPromptAttrTypes}
	models := make([]onboardingPromptModel, 0, len(wire))
	ids, keys := make(map[string]bool, len(wire)), make(map[string]bool, len(wire))
	for i, p := range wire {
		key, match := onboardingPromptKey(p.ID, i, prior)
		if !validSnowflake(p.ID) || ids[p.ID] || p.Title == "" || len(p.Options) == 0 ||
			p.Type == nil || p.Required == nil || p.SingleSelect == nil || p.InOnboarding == nil {
			return types.ListNull(promptType), fmt.Errorf("invalid or ambiguous Discord onboarding prompt at index %d. Check its ID, title, type, flags and options before applying", i)
		}
		if keys[key.ValueString()] {
			return types.ListNull(promptType), fmt.Errorf("an onboarding prompt key in state conflicts with a Discord ID. %s", onboardingStateRecovery)
		}
		ids[p.ID], keys[key.ValueString()] = true, true
		var priorOptions []onboardingOptionModel
		if match != nil {
			var diags diag.Diagnostics
			priorOptions = onboardingOptionModelsFromList(ctx, match.Options, &diags)
			if diags.HasError() {
				return types.ListNull(promptType), fmt.Errorf("reading the option keys already in state")
			}
		}
		options, err := onboardingOptionsToState(ctx, p.Options, priorOptions)
		if err != nil {
			return types.ListNull(promptType), err
		}
		models = append(models, onboardingPromptModel{
			Key:          key,
			ID:           types.StringValue(p.ID),
			Type:         types.Int64Value(*p.Type),
			Title:        types.StringValue(p.Title),
			SingleSelect: types.BoolValue(*p.SingleSelect),
			Required:     types.BoolValue(*p.Required),
			InOnboarding: types.BoolValue(*p.InOnboarding),
			Options:      options,
		})
	}
	list, d := types.ListValueFrom(ctx, promptType, models)
	if d.HasError() {
		return types.ListNull(promptType), fmt.Errorf("building prompts state")
	}
	return list, nil
}

func onboardingOptionsToState(ctx context.Context, wire []onboardingOptionWire, prior []onboardingOptionModel) (types.List, error) {
	optType := types.ObjectType{AttrTypes: onboardingOptionAttrTypes}
	models := make([]onboardingOptionModel, 0, len(wire))
	ids, keys := make(map[string]bool, len(wire)), make(map[string]bool, len(wire))
	for i, o := range wire {
		key := onboardingOptionKey(o.ID, i, prior)
		if !validSnowflake(o.ID) || ids[o.ID] || o.Title == "" ||
			o.ChannelIDs == nil || o.RoleIDs == nil || !validSnowflakes(o.ChannelIDs...) || !validSnowflakes(o.RoleIDs...) {
			return types.ListNull(optType), fmt.Errorf("invalid or ambiguous Discord onboarding option at index %d. Check its ID, title, channels and roles before applying", i)
		}
		if keys[key.ValueString()] {
			return types.ListNull(optType), fmt.Errorf("an onboarding option key in state conflicts with a Discord ID. %s", onboardingStateRecovery)
		}
		ids[o.ID], keys[key.ValueString()] = true, true
		channelIDs, hadErr := setOfStrings(ctx, o.ChannelIDs)
		if hadErr {
			return types.ListNull(optType), fmt.Errorf("building option channel_ids state")
		}
		roleIDs, hadErr := setOfStrings(ctx, o.RoleIDs)
		if hadErr {
			return types.ListNull(optType), fmt.Errorf("building option role_ids state")
		}
		emojiID, emojiName := types.StringNull(), types.StringNull()
		if o.Emoji != nil {
			if o.Emoji.ID != nil && !validSnowflake(*o.Emoji.ID) {
				return types.ListNull(optType), fmt.Errorf("invalid Discord onboarding emoji ID at option index %d. Check the custom emoji before applying", i)
			}
			emojiID = nullIfEmpty(o.Emoji.ID)
			emojiName = nullIfEmpty(o.Emoji.Name)
		}
		models = append(models, onboardingOptionModel{
			Key:           key,
			ID:            types.StringValue(o.ID),
			Title:         types.StringValue(o.Title),
			Description:   nullIfEmpty(o.Description),
			EmojiID:       emojiID,
			EmojiAnimated: types.BoolValue(o.Emoji != nil && o.Emoji.Animated),
			EmojiName:     emojiName,
			ChannelIDs:    channelIDs,
			RoleIDs:       roleIDs,
		})
	}
	list, d := types.ListValueFrom(ctx, optType, models)
	if d.HasError() {
		return types.ListNull(optType), fmt.Errorf("building options state")
	}
	return list, nil
}
