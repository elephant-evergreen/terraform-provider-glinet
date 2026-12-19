package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestPreserveOwnerKeepsKnownStateStable(t *testing.T) {
	values := map[string]attr.Value{"owner": types.StringUnknown()}
	preserveOwner(values, map[string]attr.Value{"owner": types.StringValue("token")})
	if got := values["owner"].(types.String).ValueString(); got != "token" {
		t.Fatalf("owner = %q, want token", got)
	}
}

func TestPreserveOwnerLeavesLegacyStateUnknown(t *testing.T) {
	for name, state := range map[string]types.String{"null": types.StringNull(), "empty": types.StringValue("")} {
		t.Run(name, func(t *testing.T) {
			values := map[string]attr.Value{"owner": types.StringUnknown(), "enabled": types.BoolValue(true)}
			preserveOwner(values, map[string]attr.Value{"owner": state, "enabled": types.BoolValue(false)})
			if !values["owner"].IsUnknown() {
				t.Fatal("a legacy state without an owner must plan the owner as unknown so the applied token is consistent")
			}
		})
	}
}

func TestLegacyOwnerAfterDefaultsResolve(t *testing.T) {
	v := map[string]attr.Value{"owner": types.StringUnknown(), "enabled": types.BoolValue(true)}
	preserveOwner(v, map[string]attr.Value{"owner": types.StringNull(), "enabled": types.BoolValue(true)})
	if !v["owner"].IsNull() {
		t.Fatal("unchanged settings must not trigger ownership migration")
	}
}
