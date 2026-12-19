package provider

import (
	"fmt"
	"net/netip"
	"strconv"

	"github.com/elephant-evergreen/terraform-provider-glinet/internal/router"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
)

func NewSystemSettingsResource() resource.Resource {
	return newTypedResource(typedSpec{
		TypeName:      "system_settings",
		Description:   "Manage the stock OpenWrt `system` identity settings. Destroy releases ownership and preserves the firmware section.",
		NoDelete:      true,
		PreserveUnset: []string{"log_ip", "log_remote", "log_port", "log_trailer_null"},
		Attributes: map[string]schema.Attribute{
			"log_ip":           schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Remote syslog IP address. Set an empty string to remove it. Syslog traffic is unencrypted."},
			"log_remote":       schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Enable remote logging when a destination is set. The firmware defaults to true."},
			"log_port":         schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Remote syslog port from 1 to 65535. The firmware defaults to 514."},
			"log_trailer_null": schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Separate TCP messages with a NUL byte."},
			"hostname":         schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "Router hostname."},
			"timezone":         schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "IANA time zone, such as `Asia/Tokyo`."},
			"zonename":         schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "Human-readable time zone name."},
			"log_size":         schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0), MarkdownDescription: "Log ring buffer size in KiB; zero leaves it unset."},
			"log_proto":        schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""), MarkdownDescription: "Log protocol: `udp`, `tcp`, or empty."},
			"conloglevel":      schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0), MarkdownDescription: "Console log level; zero leaves it unset."},
			"cronloglevel":     schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0), MarkdownDescription: "Cron log level; zero leaves it unset."},
		},
		Selector: func(values map[string]attr.Value) (router.Section, error) {
			options := map[string]string{
				"hostname": stringOf(values, "hostname"), "timezone": stringOf(values, "timezone"), "zonename": stringOf(values, "zonename"),
				"log_proto": stringOf(values, "log_proto"),
			}
			if ip, ok := knownString(values, "log_ip"); ok {
				options["log_ip"] = ip
			}
			if port, ok := knownInt64(values, "log_port"); ok {
				options["log_port"] = strconv.FormatInt(port, 10)
			}
			for _, key := range []string{"log_remote", "log_trailer_null"} {
				if v, ok := knownBool(values, key); ok {
					options[key] = boolString(v)
				}
			}
			for _, name := range []string{"log_size", "conloglevel", "cronloglevel"} {
				if value := int64Of(values, name); value > 0 {
					options[name] = strconv.FormatInt(value, 10)
				} else {
					options[name] = ""
				}
			}
			return router.Section{Package: "system", Type: "system", Name: "@system[0]", Options: options}, nil
		},
		ReadSelector: func(map[string]attr.Value) (router.Section, error) {
			return router.Section{Package: "system", Type: "system", Name: "@system[0]"}, nil
		},
		Load: func(section router.Section) map[string]attr.Value {
			return map[string]attr.Value{
				"hostname":         stringValue(section.Options["hostname"]),
				"timezone":         stringValue(section.Options["timezone"]),
				"zonename":         stringValue(section.Options["zonename"]),
				"log_size":         int64Value(parseOptionInt64(section.Options["log_size"])),
				"log_ip":           stringValue(section.Options["log_ip"]),
				"log_remote":       boolValue(section.Options["log_remote"] != "0"),
				"log_port":         int64Value(parseOptionInt64(defaultString(section.Options["log_port"], "514"))),
				"log_trailer_null": boolValue(section.Options["log_trailer_null"] == "1"),
				"log_proto":        stringValue(section.Options["log_proto"]),
				"conloglevel":      int64Value(parseOptionInt64(section.Options["conloglevel"])),
				"cronloglevel":     int64Value(parseOptionInt64(section.Options["cronloglevel"])),
			}
		},
		Import: func(id string) (map[string]attr.Value, error) {
			if id != "system_settings" {
				return nil, fmt.Errorf("import ID must be system_settings")
			}
			return map[string]attr.Value{}, nil
		},
		ID: func(map[string]attr.Value) (string, error) { return "system_settings", nil },
		Validate: func(values map[string]attr.Value) error {
			if port, ok := knownInt64(values, "log_port"); ok && (port < 1 || port > 65535) {
				return fmt.Errorf("log_port must be between 1 and 65535")
			}
			if ip := stringOf(values, "log_ip"); ip != "" {
				if _, err := netip.ParseAddr(ip); err != nil {
					return fmt.Errorf("log_ip must be an IP address")
				}
			}
			switch stringOf(values, "log_proto") {
			case "", "tcp", "udp":
			default:
				return fmt.Errorf("log_proto must be tcp, udp or empty")
			}
			if stringOf(values, "hostname") == "" {
				return fmt.Errorf("hostname is required")
			}
			return nil
		},
	})
}
