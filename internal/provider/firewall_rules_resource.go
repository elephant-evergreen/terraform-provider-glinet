package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/elephant-evergreen/terraform-provider-glinet/internal/router"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type firewallRulesModel struct {
	ID    types.String `tfsdk:"id"`
	Rules types.List   `tfsdk:"rules"`
}

type firewallRuleInput struct {
	Name      string
	Existing  bool
	Src       string
	Dest      string
	SrcIPs    []string
	DestIPs   []string
	Protocols []string
	SrcPorts  []string
	DestPorts []string
	Family    string
	Target    string
	Enabled   bool
	LogLimit  string
}

func NewFirewallRulesResource() resource.Resource {
	return &firewallRulesResource{}
}

type firewallRulesResource struct {
	client *router.Client
}

var (
	_ resource.Resource                = &firewallRulesResource{}
	_ resource.ResourceWithConfigure   = &firewallRulesResource{}
	_ resource.ResourceWithImportState = &firewallRulesResource{}
	_ resource.ResourceWithModifyPlan  = &firewallRulesResource{}
)

func (r *firewallRulesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_rules"
}

func (r *firewallRulesResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func firewallRuleAttributeTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"name":       types.StringType,
		"existing":   types.BoolType,
		"src":        types.StringType,
		"dest":       types.StringType,
		"src_ips":    types.SetType{ElemType: types.StringType},
		"dest_ips":   types.SetType{ElemType: types.StringType},
		"protocols":  types.SetType{ElemType: types.StringType},
		"src_ports":  types.SetType{ElemType: types.StringType},
		"dest_ports": types.SetType{ElemType: types.StringType},
		"family":     types.StringType,
		"target":     types.StringType,
		"enabled":    types.BoolType,
		"log_limit":  types.StringType,
	}
}

func firewallRuleObjectType() types.ObjectType {
	return types.ObjectType{AttrTypes: firewallRuleAttributeTypes()}
}

func firewallRulesSchema() schema.Schema {
	attributes := map[string]schema.Attribute{
		"name": schema.StringAttribute{
			Required:            true,
			MarkdownDescription: "Firewall rule name. Managed rules use a unique name; stock rules with duplicate names are distinguished by `src` and `dest`.",
		},
		"existing": schema.BoolAttribute{
			Optional: true, Computed: true, Default: booldefault.StaticBool(false),
			MarkdownDescription: "When true, preserve the current rule content and manage only its order. Use this for stock rules that are not fully managed by Terraform.",
		},
		"src": schema.StringAttribute{
			Optional: true, Computed: true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Source zone, `*`, or empty.",
		},
		"dest": schema.StringAttribute{
			Optional: true, Computed: true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Destination zone, `*`, or empty.",
		},
		"src_ips": schema.SetAttribute{
			Optional: true, Computed: true, ElementType: types.StringType,
			PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Source addresses or CIDRs.",
		},
		"dest_ips": schema.SetAttribute{
			Optional: true, Computed: true, ElementType: types.StringType,
			PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Destination addresses or CIDRs.",
		},
		"protocols": schema.SetAttribute{
			Optional: true, Computed: true, ElementType: types.StringType,
			PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Protocols, such as `tcp`, `udp`, `icmp`, or `all`.",
		},
		"src_ports": schema.SetAttribute{
			Optional: true, Computed: true, ElementType: types.StringType,
			PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Source ports or ranges.",
		},
		"dest_ports": schema.SetAttribute{
			Optional: true, Computed: true, ElementType: types.StringType,
			PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Destination ports or ranges.",
		},
		"family": schema.StringAttribute{
			Optional: true, Computed: true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Address family: `ipv4`, `ipv6`, or `any`.",
		},
		"target": schema.StringAttribute{
			Optional: true, Computed: true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Target: ACCEPT, REJECT, DROP, or LOG.",
		},
		"log_limit": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Match rate for a LOG rule, for example 5/minute. Place a separate unrestricted rejection rule after it to enforce policy."},
		"enabled": schema.BoolAttribute{
			Optional: true, Computed: true,
			PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Whether the rule is active.",
		},
	}
	return schema.Schema{
		MarkdownDescription: "Manage the complete ordered firewall rule set. Rule content, membership, and order are written in one recovery-protected transaction. Stock rules are listed with `existing = true` and keep their current content.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Stable identifier.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"rules": schema.ListNestedAttribute{
				Required:            true,
				MarkdownDescription: "Firewall rules in UCI order. Every existing rule must appear exactly once.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: attributes,
				},
			},
		},
	}
}

func (r *firewallRulesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = firewallRulesSchema()
}

func (r *firewallRulesResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.client == nil || req.Plan.Raw.IsNull() {
		return
	}
	var plan firewallRulesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || plan.Rules.IsNull() || plan.Rules.IsUnknown() {
		return
	}
	rules, diagnostics := r.fillRuleDefaults(ctx, plan.Rules)
	resp.Diagnostics.Append(diagnostics...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.Rules = rules
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

func (r *firewallRulesResource) fillRuleDefaults(ctx context.Context, list types.List) (types.List, diag.Diagnostics) {
	var diagnostics diag.Diagnostics
	actualRules, err := r.client.FirewallRules(ctx)
	if err != nil {
		diagnostics.AddError("Cannot read firewall rules", err.Error())
		return types.ListNull(firewallRuleObjectType()), diagnostics
	}
	actualByKey := map[string]firewallRuleInput{}
	actualByName := map[string][]firewallRuleInput{}
	for _, actual := range actualRules {
		input := firewallRuleInputFromSection(actual)
		actualByKey[firewallRuleInputKey(input)] = input
		actualByName[input.Name] = append(actualByName[input.Name], input)
	}
	elements := list.Elements()
	objects := make([]attr.Value, 0, len(elements))
	for _, element := range elements {
		object, ok := element.(types.Object)
		if !ok {
			diagnostics.AddError("Invalid firewall rule", "The planned rule is not an object.")
			return types.ListNull(firewallRuleObjectType()), diagnostics
		}
		values := object.Attributes()
		fill := firewallRuleInput{Enabled: true}
		if boolOf(values, "existing", false) {
			key := firewallRuleInputKey(firewallRuleInput{Name: stringOf(values, "name"), Src: stringOf(values, "src"), Dest: stringOf(values, "dest")})
			if actual, ok := actualByKey[key]; ok {
				fill = actual
			} else if candidates := actualByName[stringOf(values, "name")]; len(candidates) == 1 {
				fill = candidates[0]
			}
		}
		updated := map[string]attr.Value{}
		for name, value := range values {
			updated[name] = value
		}
		if updated["src"].IsNull() {
			updated["src"] = stringValue(fill.Src)
		}
		if updated["dest"].IsNull() {
			updated["dest"] = stringValue(fill.Dest)
		}
		if updated["family"].IsNull() {
			updated["family"] = stringValue(defaultString(fill.Family, "ipv4"))
		}
		if updated["target"].IsNull() {
			updated["target"] = stringValue(defaultString(fill.Target, "REJECT"))
		}
		if updated["log_limit"].IsNull() {
			updated["log_limit"] = stringValue(fill.LogLimit)
		}
		if updated["enabled"].IsNull() {
			updated["enabled"] = boolValue(fill.Enabled)
		}
		for name, source := range map[string][]string{
			"src_ips": fill.SrcIPs, "dest_ips": fill.DestIPs, "protocols": fill.Protocols,
			"src_ports": fill.SrcPorts, "dest_ports": fill.DestPorts,
		} {
			if updated[name].IsNull() {
				updated[name] = stringSet(source)
			}
		}
		object, objectDiagnostics := types.ObjectValue(firewallRuleAttributeTypes(), updated)
		diagnostics.Append(objectDiagnostics...)
		if diagnostics.HasError() {
			return types.ListNull(firewallRuleObjectType()), diagnostics
		}
		objects = append(objects, object)
	}
	return types.ListValue(firewallRuleObjectType(), objects)
}

func (r *firewallRulesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallRulesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || plan.Rules.IsNull() || plan.Rules.IsUnknown() {
		return
	}
	if err := r.apply(ctx, plan.Rules, types.ListNull(firewallRuleObjectType())); err != nil {
		resp.Diagnostics.AddError("Cannot apply firewall rules", err.Error())
		return
	}
	resp.Diagnostics.Append(r.read(ctx, &plan)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *firewallRulesResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state firewallRulesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || state.Rules.IsNull() {
		return
	}
	resp.Diagnostics.Append(r.read(ctx, &state)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	}
}

func (r *firewallRulesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state firewallRulesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || plan.Rules.IsNull() || plan.Rules.IsUnknown() || state.Rules.IsNull() {
		return
	}
	if err := r.apply(ctx, plan.Rules, state.Rules); err != nil {
		resp.Diagnostics.AddError("Cannot apply firewall rules", err.Error())
		return
	}
	resp.Diagnostics.Append(r.read(ctx, &plan)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *firewallRulesResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state firewallRulesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || state.Rules.IsNull() {
		return
	}
	rules, err := r.client.FirewallRules(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read firewall rules", err.Error())
		return
	}
	changes := router.Configuration{}
	for _, rule := range rules {
		if rule.Options == nil {
			rule.Options = map[string]string{}
		}
		rule.Options[router.ManagedOption] = "0"
		changes = append(changes, rule)
	}
	if err := r.client.ApplySections(ctx, changes, nil); err != nil {
		resp.Diagnostics.AddError("Cannot release firewall rule ownership", err.Error())
	}
}

func (r *firewallRulesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "firewall_rules" {
		resp.Diagnostics.AddError("Invalid import ID", "Use firewall_rules.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &firewallRulesModel{
		ID:    types.StringValue("firewall_rules"),
		Rules: types.ListValueMust(firewallRuleObjectType(), nil),
	})...)
}

func (r *firewallRulesResource) apply(ctx context.Context, planRules, stateRules types.List) error {
	planInputs, diagnostics := parseFirewallRuleInputs(ctx, planRules)
	if diagnostics.HasError() {
		return fmt.Errorf("invalid planned firewall rules")
	}
	stateInputs := []firewallRuleInput{}
	if !stateRules.IsNull() && !stateRules.IsUnknown() {
		stateInputs, diagnostics = parseFirewallRuleInputs(ctx, stateRules)
		if diagnostics.HasError() {
			return fmt.Errorf("invalid prior firewall rules")
		}
	}
	actualRules, err := r.client.FirewallRules(ctx)
	if err != nil {
		return err
	}
	desired, removed, err := reconcileFirewallRules(planInputs, stateInputs, actualRules)
	if err != nil {
		return err
	}
	return r.client.ApplyFirewallRules(ctx, desired, removed)
}

func reconcileFirewallRules(planInputs, stateInputs []firewallRuleInput, actualRules router.Configuration) (router.Configuration, router.Configuration, error) {
	actualByKey := map[string]router.Section{}
	actualByName := map[string][]router.Section{}
	for _, actual := range actualRules {
		input := firewallRuleInputFromSection(actual)
		actualByKey[firewallRuleInputKey(input)] = actual
		actualByName[input.Name] = append(actualByName[input.Name], actual)
	}
	priorManaged := map[string]bool{}
	for _, input := range stateInputs {
		if !input.Existing {
			priorManaged[input.Name] = true
		}
	}
	planNameCount := map[string]int{}
	for _, input := range planInputs {
		planNameCount[input.Name]++
	}
	desired := router.Configuration{}
	planKeys := map[string]bool{}
	inPlace := map[string]bool{}
	for _, input := range planInputs {
		if input.Name == "" {
			return nil, nil, fmt.Errorf("firewall rule name is required")
		}
		key := firewallRuleInputKey(input)
		if planKeys[key] {
			return nil, nil, fmt.Errorf("firewall rule %s is listed more than once", input.Name)
		}
		planKeys[key] = true
		if input.Existing {
			actual, ok := actualByKey[key]
			if !ok {
				return nil, nil, fmt.Errorf("existing firewall rule %s is not present; import it or remove the entry", input.Name)
			}
			desired = append(desired, actual)
			continue
		}
		if planNameCount[input.Name] == 1 && priorManaged[input.Name] {
			if candidates := actualByName[input.Name]; len(candidates) == 1 && !inPlace[candidates[0].Name] {
				section, err := firewallRuleSection(input)
				if err != nil {
					return nil, nil, err
				}
				if candidates[0].Options["target"] == "LOG" && input.Target != "LOG" {
					section.Options["limit"] = ""
				}
				section.Name = candidates[0].Name
				section.Match = nil
				desired = append(desired, section)
				inPlace[candidates[0].Name] = true
				continue
			}
		}
		section, err := firewallRuleSection(input)
		if err != nil {
			return nil, nil, err
		}
		desired = append(desired, section)
	}
	removed := router.Configuration{}
	for _, input := range stateInputs {
		key := firewallRuleInputKey(input)
		if planKeys[key] {
			continue
		}
		if input.Existing {
			return nil, nil, fmt.Errorf("existing firewall rule %s cannot be removed from the ordered policy; keep it listed", input.Name)
		}
		actual, ok := actualByKey[key]
		if !ok {
			return nil, nil, fmt.Errorf("firewall rule %s is already absent", input.Name)
		}
		if inPlace[actual.Name] {
			continue
		}
		removed = append(removed, router.Section{Package: "firewall", Name: actual.Name, Type: "rule", Absent: true})
	}
	return desired, removed, nil
}

func (r *firewallRulesResource) read(ctx context.Context, model *firewallRulesModel) diag.Diagnostics {
	var diagnostics diag.Diagnostics
	actualRules, err := r.client.FirewallRules(ctx)
	if err != nil {
		diagnostics.AddError("Cannot read firewall rules", err.Error())
		return diagnostics
	}
	elements := make([]attr.Value, 0, len(actualRules))
	for _, actual := range actualRules {
		input := firewallRuleInputFromSection(actual)
		input.Existing = !router.IsManaged(actual.Options)
		object, d := firewallRuleObject(input)
		diagnostics.Append(d...)
		if diagnostics.HasError() {
			return diagnostics
		}
		elements = append(elements, object)
	}
	model.ID = types.StringValue("firewall_rules")
	model.Rules = types.ListValueMust(firewallRuleObjectType(), elements)
	return diagnostics
}

func parseFirewallRuleInputs(ctx context.Context, list types.List) ([]firewallRuleInput, diag.Diagnostics) {
	var objects []types.Object
	diagnostics := list.ElementsAs(ctx, &objects, false)
	if diagnostics.HasError() {
		return nil, diagnostics
	}
	inputs := make([]firewallRuleInput, 0, len(objects))
	for _, object := range objects {
		values := object.Attributes()
		inputs = append(inputs, firewallRuleInput{
			Name:      stringOf(values, "name"),
			Existing:  boolOf(values, "existing", false),
			Src:       stringOf(values, "src"),
			Dest:      stringOf(values, "dest"),
			SrcIPs:    stringsOf(values, "src_ips"),
			DestIPs:   stringsOf(values, "dest_ips"),
			Protocols: stringsOf(values, "protocols"),
			SrcPorts:  stringsOf(values, "src_ports"),
			DestPorts: stringsOf(values, "dest_ports"),
			Family:    stringOf(values, "family"),
			Target:    stringOf(values, "target"),
			Enabled:   boolOf(values, "enabled", true),
			LogLimit:  stringOf(values, "log_limit"),
		})
	}
	return inputs, diagnostics
}

var logRate = regexp.MustCompile(`^[1-9][0-9]{0,7}/(second|minute|hour|day)$`)

func firewallRuleSection(input firewallRuleInput) (router.Section, error) {
	family, target := input.Family, input.Target
	if family == "" {
		family = "ipv4"
	}
	if target == "" {
		target = "REJECT"
	}
	switch target {
	case "ACCEPT", "REJECT", "DROP", "LOG":
	default:
		return router.Section{}, fmt.Errorf("rule %s target must be ACCEPT, REJECT, DROP, or LOG", input.Name)
	}
	switch family {
	case "ipv4", "ipv6", "any":
	default:
		return router.Section{}, fmt.Errorf("rule %s family must be ipv4, ipv6, or any", input.Name)
	}
	options := map[string]string{
		"name": input.Name, "family": family, "target": target,
		"enabled": boolString(input.Enabled), "src": input.Src, "dest": input.Dest,
		"proto": joinStrings(input.Protocols), "src_port": joinStrings(input.SrcPorts), "dest_port": joinStrings(input.DestPorts),
		router.ManagedOption: "1",
	}
	if input.LogLimit != "" && (target != "LOG" || !logRate.MatchString(input.LogLimit)) {
		return router.Section{}, fmt.Errorf("log_limit requires a LOG target and a positive rate such as 5/minute")
	}
	if target == "LOG" {
		options["limit"] = input.LogLimit
	}
	section := router.Section{Package: "firewall", Type: "rule", Name: "@rule[0]", Match: map[string]string{"name": input.Name}, Options: options, Lists: map[string][]string{}}
	for _, field := range []struct {
		values []string
		option string
	}{{input.SrcIPs, "src_ip"}, {input.DestIPs, "dest_ip"}} {
		switch len(field.values) {
		case 0:
			options[field.option] = ""
		case 1:
			options[field.option] = field.values[0]
		default:
			section.Lists[field.option] = field.values
		}
	}
	return section, nil
}

func firewallRuleInputFromSection(section router.Section) firewallRuleInput {
	input := firewallRuleInput{
		Name:      section.Options["name"],
		Src:       section.Options["src"],
		Dest:      section.Options["dest"],
		SrcIPs:    append(splitFields(section.Options["src_ip"]), section.Lists["src_ip"]...),
		DestIPs:   append(splitFields(section.Options["dest_ip"]), section.Lists["dest_ip"]...),
		Protocols: splitFields(section.Options["proto"]),
		SrcPorts:  splitFields(section.Options["src_port"]),
		DestPorts: splitFields(section.Options["dest_port"]),
		Family:    defaultString(section.Options["family"], "ipv4"),
		Target:    defaultString(section.Options["target"], "REJECT"),
		Enabled:   section.Options["enabled"] != "0",
	}
	if input.Target == "LOG" {
		input.LogLimit = section.Options["limit"]
	}
	if input.Name == "" {
		input.Name = section.Name
	}
	return input
}

func firewallRuleInputKey(input firewallRuleInput) string {
	return input.Name + "\x00" + input.Src + "\x00" + input.Dest
}

func firewallRuleObject(input firewallRuleInput) (types.Object, diag.Diagnostics) {
	return types.ObjectValue(firewallRuleAttributeTypes(), map[string]attr.Value{
		"name":       stringValue(input.Name),
		"existing":   boolValue(input.Existing),
		"src":        stringValue(input.Src),
		"dest":       stringValue(input.Dest),
		"src_ips":    stringSet(input.SrcIPs),
		"dest_ips":   stringSet(input.DestIPs),
		"protocols":  stringSet(input.Protocols),
		"src_ports":  stringSet(input.SrcPorts),
		"dest_ports": stringSet(input.DestPorts),
		"family":     stringValue(input.Family),
		"target":     stringValue(input.Target),
		"enabled":    boolValue(input.Enabled),
		"log_limit":  stringValue(input.LogLimit),
	})
}
