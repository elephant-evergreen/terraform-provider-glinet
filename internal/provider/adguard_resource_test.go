package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"testing"
)

func TestAdGuardSpecRoundTrip(t *testing.T) {
	spec := NewAdGuardResource().(*typedResource).spec
	values := map[string]attr.Value{"enabled": types.BoolValue(true), "override_vpn": types.BoolValue(false)}
	section, err := spec.Selector(values)
	if err != nil {
		t.Fatal(err)
	}
	if section.Package != "adguardhome" || section.Options["enabled"] != "1" {
		t.Fatalf("unexpected AdGuard: %+v", section)
	}
}

func TestAdGuardDirectDNS(t *testing.T) {
	spec := NewAdGuardResource().(*typedResource).spec
	for _, enabled := range []bool{true, false} {
		s, err := spec.Selector(map[string]attr.Value{"dns_enabled": boolValue(enabled)})
		if err != nil || s.Options["dns_enabled"] != boolString(enabled) || !spec.Load(s)["dns_enabled"].Equal(boolValue(enabled)) {
			t.Fatalf("dns_enabled=%v: %v %v", enabled, s, err)
		}
	}
	s, _ := spec.Selector(nil)
	if _, ok := s.Options["dns_enabled"]; ok {
		t.Fatal("adoption must preserve omitted DNS ownership")
	}
}

func TestClientRedirectScope(t *testing.T) {
	spec := NewFirewallRedirectResource().(*typedResource).spec
	v := map[string]attr.Value{"name": stringValue("selective"), "target": stringValue("DNAT"), "src_mac": stringValue("02:00:00:00:00:01"), "src_ip": stringValue("192.0.2.8")}
	s, err := spec.Selector(v)
	if err != nil || spec.Validate(v) != nil {
		t.Fatal(err, spec.Validate(v))
	}
	for _, k := range []string{"src_ip", "src_mac"} {
		if !spec.Load(s)[k].Equal(v[k]) {
			t.Fatal(k)
		}
	}
	v["src_mac"] = stringValue("invalid")
	if spec.Validate(v) == nil {
		t.Fatal("invalid client identifier accepted")
	}
}
