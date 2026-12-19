package provider

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/elephant-evergreen/terraform-provider-glinet/internal/router"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type typedSpec struct {
	TypeName                  string
	Description               string
	Attributes                map[string]schema.Attribute
	Selector                  func(map[string]attr.Value) (router.Section, error)
	ReadSelector              func(map[string]attr.Value) (router.Section, error)
	Load                      func(router.Section) map[string]attr.Value
	Import                    func(string) (map[string]attr.Value, error)
	ID                        func(map[string]attr.Value) (string, error)
	Validate                  func(map[string]attr.Value) error
	ValidateConfig            func(map[string]attr.Value) error
	ModifyPlan                func(plan, config, state map[string]attr.Value, creating bool) (map[string]attr.Value, error)
	AuthorizeWrite            func(*router.Client, map[string]attr.Value) error
	PreserveUnset             []string
	UpdateSelector            func(plan, state map[string]attr.Value) (router.Section, error)
	Secrets                   func(map[string]attr.Value) map[string]string
	WriteOnly                 []string
	RequireExisting           bool
	NoDelete                  bool
	DeleteBehaviorDescription string
	SchemaVersion             int64
	UpgradeState              func(context.Context, resource.UpgradeStateRequest, *resource.UpgradeStateResponse)
}

type typedResource struct {
	client    *router.Client
	spec      typedSpec
	attrTypes map[string]attr.Type
	schema    schema.Schema
}

var (
	_ resource.Resource                   = &typedResource{}
	_ resource.ResourceWithConfigure      = &typedResource{}
	_ resource.ResourceWithImportState    = &typedResource{}
	_ resource.ResourceWithValidateConfig = &typedResource{}
	_ resource.ResourceWithModifyPlan     = &typedResource{}
	_ resource.ResourceWithUpgradeState   = &typedResource{}
)

func newTypedResource(spec typedSpec) resource.Resource {
	attributes := map[string]schema.Attribute{}
	for name, attribute := range spec.Attributes {
		attributes[name] = attribute
	}
	attributes["id"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Stable import identifier."}
	attributes["uci_section"] = schema.StringAttribute{Computed: true, MarkdownDescription: "Resolved UCI section name on the router."}
	description := spec.DeleteBehaviorDescription
	if description == "" {
		description = "Destroy behavior. `forget` releases Terraform ownership and preserves the UCI section; `delete` removes a Terraform-created named section. Firmware-owned anonymous sections are always preserved."
	}
	attributes["owner"] = schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "Owner token recorded with the router section. It detects another Terraform state that manages the same section.",
	}
	attributes["delete_behavior"] = schema.StringAttribute{
		Optional: true, Computed: true, Default: stringdefault.StaticString("forget"),
		MarkdownDescription: description,
		Validators:          []validator.String{deleteBehaviorValidator{}},
	}
	attrTypes := map[string]attr.Type{
		"id":              types.StringType,
		"uci_section":     types.StringType,
		"delete_behavior": types.StringType,
		"owner":           types.StringType,
	}
	for name, attribute := range attributes {
		if name == "id" || name == "uci_section" || name == "delete_behavior" || name == "owner" {
			continue
		}
		attrTypes[name] = attribute.GetType()
	}
	return &typedResource{
		spec:      spec,
		attrTypes: attrTypes,
		schema: schema.Schema{
			MarkdownDescription: spec.Description,
			Attributes:          attributes,
			Version:             spec.SchemaVersion,
		},
	}
}

func (r *typedResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.spec.TypeName
}

func (r *typedResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = r.schema
}

func (r *typedResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	if r.spec.UpgradeState == nil || r.schema.Version == 0 {
		return nil
	}
	return map[int64]resource.StateUpgrader{
		r.schema.Version - 1: {StateUpgrader: r.spec.UpgradeState},
	}
}

func (r *typedResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*router.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", "Expected a router client.")
		return
	}
	r.client = client
}

func (r *typedResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var object types.Object
	resp.Diagnostics.Append(req.Config.Get(ctx, &object)...)
	if resp.Diagnostics.HasError() || object.IsNull() || object.IsUnknown() {
		return
	}
	values := object.Attributes()
	if r.spec.NoDelete {
		behavior := stringOf(values, "delete_behavior")
		if behavior == "" {
			behavior = "forget"
		}
		if behavior != "forget" {
			resp.Diagnostics.AddAttributeError(path.Root("delete_behavior"), "Invalid delete behavior", "This resource preserves the router section; delete_behavior must be forget.")
		}
	}
	if r.spec.ValidateConfig == nil {
		return
	}
	if err := r.spec.ValidateConfig(values); err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
	}
}

func (r *typedResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.Config.Raw.IsNull() {
		return
	}
	var plan types.Object
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || plan.IsNull() || plan.IsUnknown() {
		return
	}
	var config types.Object
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.IsNull() || config.IsUnknown() {
		return
	}
	values := map[string]attr.Value{}
	for name, value := range plan.Attributes() {
		values[name] = value
	}
	stateValues := map[string]attr.Value{}
	if !req.State.Raw.IsNull() {
		var state types.Object
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if !state.IsNull() && !state.IsUnknown() {
			for name, value := range state.Attributes() {
				stateValues[name] = value
			}
		}
	}
	preserveUnsetAttributes(values, config.Attributes(), stateValues, r.spec.PreserveUnset)
	r.preserveIdentity(values, stateValues)
	if r.spec.ModifyPlan != nil {
		updated, err := r.spec.ModifyPlan(values, config.Attributes(), stateValues, req.State.Raw.IsNull())
		if err != nil {
			resp.Diagnostics.AddError("Cannot plan configuration", err.Error())
			return
		}
		values = updated
	}
	preserveOwner(values, stateValues)
	object, diagnostics := types.ObjectValue(r.attrTypes, values)
	resp.Diagnostics.Append(diagnostics...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.Plan.Set(ctx, object)...)
	}
}

func preserveOwner(values, stateValues map[string]attr.Value) {
	owner, ok := stateValues["owner"].(types.String)
	if !ok || owner.IsUnknown() {
		return
	}
	if owner.IsNull() || owner.ValueString() == "" {
		for key, value := range values {
			if key != "owner" && !value.Equal(stateValues[key]) {
				return
			}
		}
	}
	values["owner"] = owner
}

func (r *typedResource) preserveIdentity(plan, state map[string]attr.Value) {
	stateID, ok := state["id"].(types.String)
	if !ok || stateID.IsNull() || stateID.IsUnknown() {
		return
	}
	id, err := r.spec.ID(plan)
	if err != nil || id != stateID.ValueString() {
		return
	}
	for name, attribute := range r.schema.Attributes {
		if !attribute.IsRequired() {
			continue
		}
		planValue, ok := plan[name]
		if !ok {
			continue
		}
		stateValue, ok := state[name]
		if !ok || stateValue.IsNull() || stateValue.IsUnknown() || planValue.IsNull() || planValue.IsUnknown() || !planValue.Equal(stateValue) {
			return
		}
	}
	plan["id"] = stateID
	section, ok := state["uci_section"].(types.String)
	if !ok || section.IsNull() || section.IsUnknown() {
		return
	}
	plan["uci_section"] = section
}

func preserveUnsetAttributes(plan, config, state map[string]attr.Value, names []string) {
	for _, name := range names {
		if _, ok := plan[name]; !ok {
			continue
		}
		if value, ok := config[name]; ok && !value.IsNull() {
			continue
		}
		value, ok := state[name]
		if !ok || value.IsNull() || value.IsUnknown() {
			continue
		}
		plan[name] = value
	}
}

func (r *typedResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var object types.Object
	resp.Diagnostics.Append(req.Plan.Get(ctx, &object)...)
	if resp.Diagnostics.HasError() || object.IsNull() || object.IsUnknown() {
		return
	}
	values := object.Attributes()
	resp.Diagnostics.Append(r.mergeWriteOnly(ctx, req.Config, values)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.validate(values); err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
		return
	}
	if err := r.authorize(values); err != nil {
		resp.Diagnostics.AddError("Cannot change this resource", err.Error())
		return
	}
	section, err := r.spec.Selector(values)
	if err != nil {
		resp.Diagnostics.AddError("Cannot build section", err.Error())
		return
	}
	if r.spec.RequireExisting {
		_, found, err := r.client.ReadSection(ctx, section)
		if err != nil {
			resp.Diagnostics.AddError("Cannot read section before adoption", err.Error())
			return
		}
		if !found {
			resp.Diagnostics.AddError("Section not found", "This resource adopts an existing router section; "+section.Package+"."+section.Name+" does not exist.")
			return
		}
	}
	existing, found, err := r.client.ReadSection(ctx, section)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read section before create", err.Error())
		return
	}
	if found && router.ManagedOwner(existing.Options) != "" {
		resp.Diagnostics.AddError("Section is owned by another configuration", "The router section "+existing.Name+" is already managed by another Terraform state. Import it or remove it from the other configuration before creating it here.")
		return
	}
	token, err := newOwnerToken()
	if err != nil {
		resp.Diagnostics.AddError("Cannot generate the ownership token", err.Error())
		return
	}
	if section.Options == nil {
		section.Options = map[string]string{}
	}
	router.SetManagedOwner(section.Options, token)
	claim := ownershipClaim(section.Package, resolvedSectionName(section, existing, found), observedOwner(existing.Options, found))
	if err := r.client.ApplySectionsOwned(ctx, router.Configuration{section}, r.secrets(values), claim); err != nil {
		resp.Diagnostics.AddError("Cannot apply section", err.Error())
		return
	}
	actual, ok, err := r.client.ReadSection(ctx, section)
	if err != nil || !ok {
		resp.Diagnostics.AddError("Cannot read the applied section", "The section could not be read back after the change.")
		return
	}
	object, diagnostics := r.stateObject(values, actual, token)
	resp.Diagnostics.Append(diagnostics...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, object)...)
	}
}

func (r *typedResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var object types.Object
	resp.Diagnostics.Append(req.State.Get(ctx, &object)...)
	if resp.Diagnostics.HasError() || object.IsNull() {
		return
	}
	values := object.Attributes()
	selector := r.spec.Selector
	if r.spec.ReadSelector != nil {
		selector = r.spec.ReadSelector
	}
	section, err := selector(values)
	if err != nil {
		resp.Diagnostics.AddError("Cannot build section selector", err.Error())
		return
	}
	actual, found, err := r.client.ReadSection(ctx, section)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read section", err.Error())
		return
	}
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	stateOwner := ownerFromValues(values)
	routerOwner := router.ManagedOwner(actual.Options)
	if ownerConflict(routerOwner, stateOwner) {
		resp.Diagnostics.AddError("Section is owned by another configuration", "The router section "+actual.Name+" is managed by a different Terraform state (owner token "+routerOwner+"). Remove it from that configuration or import it there before changing it here.")
		return
	}
	owner := stateOwner
	if owner == "" {
		owner = routerOwner
	}
	object, diagnostics := r.stateObject(values, actual, owner)
	resp.Diagnostics.Append(diagnostics...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, object)...)
	}
}

func (r *typedResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var object types.Object
	resp.Diagnostics.Append(req.Plan.Get(ctx, &object)...)
	if resp.Diagnostics.HasError() || object.IsNull() || object.IsUnknown() {
		return
	}
	values := object.Attributes()
	resp.Diagnostics.Append(r.mergeWriteOnly(ctx, req.Config, values)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.validate(values); err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
		return
	}
	if err := r.authorize(values); err != nil {
		resp.Diagnostics.AddError("Cannot change this resource", err.Error())
		return
	}
	section, err := r.updateSection(ctx, values, req.State)
	if err != nil {
		resp.Diagnostics.AddError("Cannot build section", err.Error())
		return
	}
	existing, found, err := r.client.ReadSection(ctx, section)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read section before update", err.Error())
		return
	}
	var stateObject types.Object
	resp.Diagnostics.Append(req.State.Get(ctx, &stateObject)...)
	if resp.Diagnostics.HasError() {
		return
	}
	stateOwner := ownerFromValues(stateObject.Attributes())
	if found && releasedFromManagement(existing) {
		resp.Diagnostics.AddError("Section was released from provider management", "The router section "+existing.Name+" is no longer managed by this configuration. Import it again before changing it.")
		return
	}
	if found && ownerConflict(router.ManagedOwner(existing.Options), stateOwner) {
		resp.Diagnostics.AddError("Section is owned by another configuration", "The router section "+existing.Name+" is managed by a different Terraform state. Remove it from that configuration or import it there before changing it here.")
		return
	}
	token := stateOwner
	if token == "" {
		token, err = newOwnerToken()
		if err != nil {
			resp.Diagnostics.AddError("Cannot generate the ownership token", err.Error())
			return
		}
	}
	if section.Options == nil {
		section.Options = map[string]string{}
	}
	router.SetManagedOwner(section.Options, token)
	claim := ownershipClaim(section.Package, resolvedSectionName(section, existing, found), observedOwner(existing.Options, found))
	if err := r.client.ApplySectionsOwned(ctx, router.Configuration{section}, r.secrets(values), claim); err != nil {
		resp.Diagnostics.AddError("Cannot apply section", err.Error())
		return
	}
	actual, ok, err := r.client.ReadSection(ctx, section)
	if err != nil || !ok {
		resp.Diagnostics.AddError("Cannot read the applied section", "The section could not be read back after the change.")
		return
	}
	object, diagnostics := r.stateObject(values, actual, token)
	resp.Diagnostics.Append(diagnostics...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, object)...)
	}
}

func (r *typedResource) updateSection(ctx context.Context, values map[string]attr.Value, state tfsdk.State) (router.Section, error) {
	if r.spec.UpdateSelector == nil {
		return r.spec.Selector(values)
	}
	stateValues := map[string]attr.Value{}
	if !state.Raw.IsNull() && state.Raw.IsKnown() {
		var object types.Object
		if diagnostics := state.Get(ctx, &object); diagnostics.HasError() {
			return router.Section{}, fmt.Errorf("cannot read prior state")
		}
		if !object.IsNull() && !object.IsUnknown() {
			for name, value := range object.Attributes() {
				stateValues[name] = value
			}
		}
	}
	return r.spec.UpdateSelector(values, stateValues)
}

func newOwnerToken() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func ownerFromValues(values map[string]attr.Value) string {
	if value, ok := values["owner"].(types.String); ok && !value.IsNull() && !value.IsUnknown() {
		return value.ValueString()
	}
	return ""
}

func ownerConflict(routerOwner, stateOwner string) bool {
	return routerOwner != "" && stateOwner != "" && routerOwner != stateOwner
}

func releasedFromManagement(section router.Section) bool {
	return section.Options[router.ManagedOption] == "0"
}

func (r *typedResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var object types.Object
	resp.Diagnostics.Append(req.State.Get(ctx, &object)...)
	if resp.Diagnostics.HasError() || object.IsNull() {
		return
	}
	values := object.Attributes()
	selector := r.spec.Selector
	if r.spec.ReadSelector != nil {
		selector = r.spec.ReadSelector
	}
	section, err := selector(values)
	if err != nil {
		resp.Diagnostics.AddError("Cannot build section selector", err.Error())
		return
	}
	actual, found, err := r.client.ReadSection(ctx, section)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read section before destroy", err.Error())
		return
	}
	if !found {
		return
	}
	stateOwner := ownerFromValues(values)
	if ownerConflict(router.ManagedOwner(actual.Options), stateOwner) {
		resp.Diagnostics.AddError("Section is owned by another configuration", "The router section "+actual.Name+" is managed by a different Terraform state. Release it from that configuration before destroying it here.")
		return
	}
	claim := ownershipClaim(actual.Package, actual.Name, router.ManagedOwner(actual.Options))
	if r.spec.NoDelete {
		if err := r.client.ForgetSection(ctx, section, claim); err != nil {
			resp.Diagnostics.AddError("Cannot release section ownership", err.Error())
		}
		return
	}
	deleteBehavior := "forget"
	if value, ok := values["delete_behavior"].(types.String); ok && !value.IsNull() && !value.IsUnknown() {
		deleteBehavior = value.ValueString()
	}
	if deleteBehavior == "delete" && actual.Name != "" && !isAnonymousSection(actual.Name) {
		if !router.IsManaged(actual.Options) {
			resp.Diagnostics.AddError("Section is not managed by the provider", "The router section "+actual.Name+" does not carry the provider ownership marker, so destroy will not delete it. Inspect the section and import it before deleting.")
			return
		}
		absent := router.Section{Package: actual.Package, Name: actual.Name, Type: actual.Type, Absent: true}
		if err := r.client.ApplySectionsOwned(ctx, router.Configuration{absent}, nil, claim); err != nil {
			resp.Diagnostics.AddError("Cannot delete section", err.Error())
		}
		return
	}
	if err := r.client.ForgetSection(ctx, section, claim); err != nil {
		resp.Diagnostics.AddError("Cannot release section ownership", err.Error())
	}
}

func (r *typedResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	values, err := r.spec.Import(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	id, err := r.spec.ID(values)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	values["id"] = types.StringValue(id)
	values["uci_section"] = types.StringNull()
	values["delete_behavior"] = types.StringValue("forget")
	for name, valueType := range r.attrTypes {
		if _, ok := values[name]; !ok {
			values[name] = nullValue(valueType)
		}
	}
	for _, name := range r.spec.WriteOnly {
		if valueType, ok := r.attrTypes[name]; ok {
			values[name] = nullValue(valueType)
		}
	}
	object, diagnostics := types.ObjectValue(r.attrTypes, values)
	resp.Diagnostics.Append(diagnostics...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, object)...)
}

func (r *typedResource) authorize(values map[string]attr.Value) error {
	if r.spec.AuthorizeWrite == nil {
		return nil
	}
	return r.spec.AuthorizeWrite(r.client, values)
}

func (r *typedResource) validate(values map[string]attr.Value) error {
	if r.spec.Validate == nil {
		return nil
	}
	return r.spec.Validate(values)
}

func (r *typedResource) stateObject(planned map[string]attr.Value, actual router.Section, owner string) (types.Object, diag.Diagnostics) {
	values := map[string]attr.Value{}
	for key, value := range planned {
		values[key] = value
	}
	loaded := r.spec.Load(actual)
	for key, value := range loaded {
		values[key] = value
	}
	r.preserveWriteOnlyVersions(planned, values)
	for key, valueType := range r.attrTypes {
		if _, ok := values[key]; !ok {
			values[key] = nullValue(valueType)
		}
	}
	for _, key := range r.spec.WriteOnly {
		if valueType, ok := r.attrTypes[key]; ok {
			values[key] = nullValue(valueType)
		}
	}
	id, err := r.spec.ID(planned)
	if err != nil {
		return types.Object{}, diag.Diagnostics{diag.NewErrorDiagnostic("Cannot determine section identity", err.Error())}
	}
	values["id"] = types.StringValue(id)
	values["uci_section"] = types.StringValue(actual.Name)
	deleteBehavior, ok := planned["delete_behavior"].(types.String)
	if !ok || deleteBehavior.IsNull() || deleteBehavior.IsUnknown() {
		deleteBehavior = types.StringValue("forget")
	}
	values["delete_behavior"] = deleteBehavior
	if owner == "" {
		values["owner"] = types.StringNull()
	} else {
		values["owner"] = types.StringValue(owner)
	}
	return types.ObjectValue(r.attrTypes, values)
}

func (r *typedResource) preserveWriteOnlyVersions(planned, values map[string]attr.Value) {
	for _, key := range r.spec.WriteOnly {
		version := strings.TrimSuffix(key, "_wo") + "_version"
		value, ok := planned[version]
		if !ok || value.IsNull() || value.IsUnknown() {
			continue
		}
		values[version] = value
	}
}

func (r *typedResource) mergeWriteOnly(ctx context.Context, config tfsdk.Config, values map[string]attr.Value) diag.Diagnostics {
	var object types.Object
	diagnostics := config.Get(ctx, &object)
	if diagnostics.HasError() || object.IsNull() || object.IsUnknown() {
		return diagnostics
	}
	for _, name := range r.spec.WriteOnly {
		if value, ok := object.Attributes()[name]; ok && !value.IsNull() && !value.IsUnknown() {
			values[name] = value
		}
	}
	return diagnostics
}

func (r *typedResource) secrets(values map[string]attr.Value) map[string]string {
	if r.spec.Secrets == nil {
		return nil
	}
	return r.spec.Secrets(values)
}

func isAnonymousSection(name string) bool {
	return len(name) > 1 && name[0] == '@'
}

func resolvedSectionName(selector, actual router.Section, found bool) string {
	if found {
		return actual.Name
	}
	if isAnonymousSection(selector.Name) {
		return router.AnonymousSectionName(selector.Package, selector.Type, selector.Match)
	}
	return selector.Name
}

func observedOwner(options map[string]string, found bool) string {
	if !found {
		return ""
	}
	return router.ManagedOwner(options)
}

func ownershipClaim(packageName, sectionName, token string) *router.OwnerClaim {
	if sectionName == "" || isAnonymousSection(sectionName) {
		return nil
	}
	return &router.OwnerClaim{Package: packageName, Section: sectionName, Token: token}
}

type nonEmptyStringValidator struct{}

func (nonEmptyStringValidator) Description(context.Context) string {
	return "value must not be empty"
}

func (nonEmptyStringValidator) MarkdownDescription(context.Context) string {
	return "value must not be empty"
}

func (nonEmptyStringValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if req.ConfigValue.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Empty value", "value must not be empty.")
	}
}

type oneOfStringValidator struct{ allowed []string }

func (v oneOfStringValidator) Description(context.Context) string {
	return "value must be one of " + strings.Join(v.allowed, ", ")
}

func (v oneOfStringValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v oneOfStringValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	value := req.ConfigValue.ValueString()
	for _, allowed := range v.allowed {
		if value == allowed {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", "value must be one of: "+strings.Join(v.allowed, ", ")+".")
}

type deleteBehaviorValidator struct{}

func (deleteBehaviorValidator) Description(context.Context) string {
	return "value must be forget or delete"
}

func (deleteBehaviorValidator) MarkdownDescription(context.Context) string {
	return "value must be `forget` or `delete`"
}

func (deleteBehaviorValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	value := req.ConfigValue.ValueString()
	if value != "forget" && value != "delete" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid delete_behavior", "delete_behavior must be forget or delete.")
	}
}
