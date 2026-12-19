package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSystemSettingsSpecRoundTrip(t *testing.T) {
	spec := NewSystemSettingsResource().(*typedResource).spec
	values := map[string]attr.Value{"hostname": types.StringValue("flint2"), "timezone": types.StringValue("Asia/Tokyo"), "zonename": types.StringValue("JST")}
	section, err := spec.Selector(values)
	if err != nil {
		t.Fatal(err)
	}
	if section.Package != "system" || section.Type != "system" || section.Options["timezone"] != "Asia/Tokyo" {
		t.Fatalf("unexpected system section: %+v", section)
	}
	loaded := spec.Load(section)
	if loaded["hostname"].(types.String).ValueString() != "flint2" {
		t.Fatalf("unexpected round trip: %+v", loaded)
	}
}

func TestRemoteLogging(t *testing.T) {
	spec := NewSystemSettingsResource().(*typedResource).spec
	v := map[string]attr.Value{"hostname": stringValue("example"), "log_remote": boolValue(true), "log_ip": stringValue("192.0.2.1"), "log_port": int64Value(1514), "log_proto": stringValue("tcp"), "log_trailer_null": boolValue(true)}
	s, err := spec.Selector(v)
	if err != nil || spec.Validate(v) != nil {
		t.Fatal(err, spec.Validate(v))
	}
	for k, a := range v {
		if !spec.Load(s)[k].Equal(a) {
			t.Fatal(k)
		}
	}
	v["log_port"] = int64Value(65536)
	if spec.Validate(v) == nil {
		t.Fatal("invalid port accepted")
	}
	s, _ = spec.Selector(nil)
	for _, k := range []string{"log_remote", "log_ip", "log_port", "log_file", "log_trailer_null"} {
		if _, ok := s.Options[k]; ok {
			t.Fatal(k)
		}
	}
}
