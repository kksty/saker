package model

import (
	"strings"
	"testing"
)

func TestValidateFactShapeServiceTitle(t *testing.T) {
	scope := &FactScope{Kind: ScopeService, Value: "443"}
	valid := []struct {
		name string
		host string
		port string
	}{
		{"10.0.0.5:443", "10.0.0.5", "443"},
		{"10.0.0.5:443 根路径统一拒绝", "10.0.0.5", "443"},
		{"10.0.0.5:443\tTLS 指纹", "10.0.0.5", "443"},
		{"10.0.0.5:443 GET /admin 403", "10.0.0.5", "443"},
		{"Example.COM:8443 管理面", "Example.COM", "8443"},
		{"10.0.0.5:1", "10.0.0.5", "1"},
		{"10.0.0.5:65535", "10.0.0.5", "65535"},
		{"[2001:db8::1]:443 TLS", "2001:db8::1", "443"},
		{"[2001:DB8::1]:443 TLS", "2001:DB8::1", "443"},
		{" 10.0.0.5:443 描述 ", "10.0.0.5", "443"},
		{"localhost:3000", "localhost", "3000"},
		{"web_01:8080 内部服务", "web_01", "8080"},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			warnings, err := ValidateFactShape("service", scope, tc.name)
			if err != nil {
				t.Fatalf("ValidateFactShape(%q) err = %v", tc.name, err)
			}
			if len(warnings) != 0 {
				t.Fatalf("ValidateFactShape(%q) warnings = %v, want none", tc.name, warnings)
			}
			f := Fact{Kind: "service", AppliesTo: scope, Title: tc.name}
			host, port, ok := f.RawService()
			if !ok || host != tc.host || port != tc.port {
				t.Fatalf("RawService(%q) = %q/%q/%v, want %q/%q/true", tc.name, host, port, ok, tc.host, tc.port)
			}
		})
	}

	invalid := []string{
		"",
		"   ",
		"10.0.0.5",
		"10.0.0.5 描述",
		":443",
		"10.0.0.5:",
		"10.0.0.5:0",
		"10.0.0.5:65536",
		"10.0.0.5:abc",
		"10.0.0.5:-1",
		"10.0.0.5:443/path",
		"10.0.0.5:443描述",
		"10.0.0.5:443，描述",
		"http://10.0.0.5:443",
		"https://example.com:443 描述",
		"10.0.0.5:443:80",
		"foo:bar:443 描述",
		"10.0.0.5 :443",
		"10. 0.0.5:443 描述",
		"10.0.0.5,443 描述",
		"user@10.0.0.5:443",
		"服务 10.0.0.5:443",
		"2001:db8::1",
		"2001:db8::1:443",
		"2001:db8::1 描述",
		"[2001:db8::1]",
		"[2001:db8::1] 描述",
		"[2001:db8::1]:0",
		"[2001:db8::1]:443:8443",
	}
	for _, title := range invalid {
		t.Run("invalid/"+title, func(t *testing.T) {
			_, err := ValidateFactShape("service", scope, title)
			if err == nil {
				t.Fatalf("ValidateFactShape(%q) accepted, want rejection", title)
			}
			if !strings.Contains(err.Error(), "host:port") {
				t.Fatalf("error does not explain host:port shape: %v", err)
			}
			f := Fact{Kind: "service", AppliesTo: scope, Title: title}
			if host, port, ok := f.RawService(); ok {
				t.Fatalf("RawService(%q) = %q/%q/true, want false", title, host, port)
			}
		})
	}
}

func TestValidateFactShapeServiceScope(t *testing.T) {
	title := "10.0.0.5:443 描述"
	warnings, err := ValidateFactShape("service", nil, title)
	if err != nil {
		t.Fatalf("service with omitted scope rejected: %v", err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "applies_to.kind=service") || !strings.Contains(warnings[0], "端口/服务级 selector") {
		t.Fatalf("omitted scope warnings = %v, want the applies_to.kind=service suggestion", warnings)
	}

	for _, kind := range []string{ScopeHost, ScopeService} {
		scope := &FactScope{Kind: kind, Value: "10.0.0.5"}
		warnings, err := ValidateFactShape("service", scope, title)
		if err != nil || len(warnings) != 0 {
			t.Fatalf("service scope kind=%s: warnings=%v err=%v, want nil nil", kind, warnings, err)
		}
		f := Fact{Kind: "service", AppliesTo: scope, Title: title}
		if host, port, ok := f.RawService(); !ok || host != "10.0.0.5" || port != "443" {
			t.Fatalf("RawService with scope kind=%s = %q/%q/%v", kind, host, port, ok)
		}
	}

	for _, kind := range []string{ScopeEndpoint, ScopePrefix, ScopeRepo, ScopeFile, ScopeCommit} {
		scope := &FactScope{Kind: kind, Value: "x"}
		warnings, err := ValidateFactShape("service", scope, title)
		if err == nil {
			t.Fatalf("service scope kind=%s accepted, want rejection", kind)
		}
		if len(warnings) != 0 {
			t.Fatalf("service scope kind=%s warnings = %v, want none", kind, warnings)
		}
		for _, want := range []string{"端点行为/否定观察改用 kind=note，保留 applies_to、result:* 与原件", "kind=" + kind} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("service scope kind=%s err = %q, want %q", kind, err, want)
			}
		}
		f := Fact{Kind: "service", AppliesTo: scope, Title: title}
		if host, port, ok := f.RawService(); ok {
			t.Fatalf("RawService with scope kind=%s = %q/%q/true, want false", kind, host, port)
		}
	}
}

func TestValidateFactShapeHostTitle(t *testing.T) {
	scope := &FactScope{Kind: ScopeHost, Value: "10.0.0.5"}
	valid := []struct {
		name string
		host string
	}{
		{"10.0.0.5", "10.0.0.5"},
		{"10.0.0.5 开放 22", "10.0.0.5"},
		{"10.0.0.5:8080", "10.0.0.5"},
		{"10.0.0.5:8080 描述", "10.0.0.5"},
		{"example.com", "example.com"},
		{"example.com:443 描述", "example.com"},
		{"Web.Example.COM:443 描述", "Web.Example.COM"},
		{"2001:db8::1", "2001:db8::1"},
		{"2001:db8::1 描述", "2001:db8::1"},
		{"2001:DB8::1 描述", "2001:DB8::1"},
		{"[2001:db8::1]", "2001:db8::1"},
		{"[2001:db8::1] 描述", "2001:db8::1"},
		{"[2001:db8::1]:443 描述", "2001:db8::1"},
		{"::1", "::1"},
		{"localhost 测试", "localhost"},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			warnings, err := ValidateFactShape("host", scope, tc.name)
			if err != nil || len(warnings) != 0 {
				t.Fatalf("ValidateFactShape(%q) = warnings %v, err %v; want nil nil", tc.name, warnings, err)
			}
			f := Fact{Kind: "host", AppliesTo: scope, Title: tc.name}
			host, ok := f.RawHost()
			if !ok || host != tc.host {
				t.Fatalf("RawHost(%q) = %q/%v, want %q/true", tc.name, host, ok, tc.host)
			}
		})
	}

	invalid := []string{
		"",
		"   ",
		"http://10.0.0.5",
		"https://example.com 描述",
		"10.0.0.5/path",
		"example.com/path 描述",
		"10.0.0.5:abc 描述",
		"10.0.0.5:0 描述",
		"10.0.0.5:65536 描述",
		"10.0.0.5:443/path",
		"10.0.0.5:443:8080 描述",
		"foo:bar:443 描述",
		"10. 0.0.5:443 描述",
		"10.0.0.5.",
		"10.0.0.999",
		":443",
		"10.0.0.5:",
		"user@example.com",
		"*.example.com",
		"2001:db8::zz",
		"2001:db8::1:443/path",
		"[2001:db8::zz]:443",
		"[::1]:443/path",
		"[::1]描述",
		"[]:443",
	}
	for _, title := range invalid {
		t.Run("invalid/"+title, func(t *testing.T) {
			_, err := ValidateFactShape("host", scope, title)
			if err == nil {
				t.Fatalf("ValidateFactShape(%q) accepted, want rejection", title)
			}
			if !strings.Contains(err.Error(), "合法 host") {
				t.Fatalf("error does not explain host shape: %v", err)
			}
			f := Fact{Kind: "host", AppliesTo: scope, Title: title}
			if host, ok := f.RawHost(); ok {
				t.Fatalf("RawHost(%q) = %q/true, want false", title, host)
			}
		})
	}
}

func TestValidateFactShapeHostScope(t *testing.T) {
	title := "10.0.0.5 开放 22"
	for _, scope := range []*FactScope{nil, {Kind: ScopeHost, Value: "10.0.0.5"}} {
		warnings, err := ValidateFactShape("host", scope, title)
		if err != nil || len(warnings) != 0 {
			t.Fatalf("host scope %+v: warnings=%v err=%v, want nil nil", scope, warnings, err)
		}
	}
	for _, kind := range []string{ScopeEndpoint, ScopePrefix, ScopeService, ScopeRepo, ScopeFile, ScopeCommit} {
		scope := &FactScope{Kind: kind, Value: "x"}
		warnings, err := ValidateFactShape("host", scope, title)
		if err == nil {
			t.Fatalf("host scope kind=%s accepted, want rejection", kind)
		}
		if len(warnings) != 0 {
			t.Fatalf("host scope kind=%s warnings = %v, want none", kind, warnings)
		}
		for _, want := range []string{"只允许省略或 host", "端点行为/否定观察改用 kind=note，保留 applies_to、result:* 与原件"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("host scope kind=%s err = %q, want %q", kind, err, want)
			}
		}
		f := Fact{Kind: "host", AppliesTo: scope, Title: title}
		if host, ok := f.RawHost(); ok {
			t.Fatalf("RawHost with scope kind=%s = %q/true, want false", kind, host)
		}
	}
}

func TestValidateFactShapeLeavesOtherKindsAlone(t *testing.T) {
	for _, kind := range []string{"note", "vuln", "access", "cred", "loot", "artifact", "source", "playbook"} {
		for _, scope := range []*FactScope{nil, {Kind: ScopeEndpoint, Value: "/admin"}, {Kind: ScopePrefix, Value: "/api"}, {Kind: ScopeRepo, Value: "app"}} {
			warnings, err := ValidateFactShape(kind, scope, "不是 host:port 的自由标题")
			if err != nil || warnings != nil {
				t.Fatalf("kind=%s scope=%+v: warnings=%v err=%v, want nil nil", kind, scope, warnings, err)
			}
		}
	}
}

func TestRawServiceRequiresKindScopeAndTitle(t *testing.T) {
	service := Fact{Kind: "service", Title: "10.0.0.5:443 描述"}
	host := Fact{Kind: "host", Title: "10.0.0.5:443 描述"}
	if _, _, ok := host.RawService(); ok {
		t.Fatal("host fact must not expose RawService")
	}
	if _, _, ok := service.RawService(); !ok {
		t.Fatal("scopeless service fact lost its raw value")
	}
	for _, kind := range []string{ScopeEndpoint, ScopePrefix, ScopeRepo, ScopeFile, ScopeCommit} {
		f := Fact{Kind: "service", AppliesTo: &FactScope{Kind: kind, Value: "x"}, Title: "10.0.0.5:443"}
		if h, p, ok := f.RawService(); ok {
			t.Fatalf("service scope kind=%s returned %q/%q", kind, h, p)
		}
	}
	for _, title := range []string{"10.0.0.5", "10.0.0.5:0 描述", "10.0.0.5:70000 描述", "http://10.0.0.5:443", "10.0.0.5:443/path", "2001:db8::1"} {
		f := Fact{Kind: "service", Title: title}
		if h, p, ok := f.RawService(); ok {
			t.Fatalf("title %q returned %q/%q", title, h, p)
		}
	}
}

func TestRawHostRequiresKindScopeAndTitle(t *testing.T) {
	service := Fact{Kind: "service", Title: "10.0.0.5:443 描述"}
	if host, ok := service.RawHost(); ok {
		t.Fatalf("service fact exposed RawHost %q", host)
	}
	for _, scope := range []*FactScope{{Kind: ScopeEndpoint, Value: "/"}, {Kind: ScopeService, Value: "443"}, {Kind: ScopeRepo, Value: "app"}} {
		f := Fact{Kind: "host", AppliesTo: scope, Title: "10.0.0.5"}
		if host, ok := f.RawHost(); ok {
			t.Fatalf("host scope kind=%s exposed RawHost %q", scope.Kind, host)
		}
	}
	for _, title := range []string{"10.0.0.5", "10.0.0.5 开放 22", "10.0.0.5:8080 描述", "2001:db8::1", "[2001:db8::1]:443 描述", "::1"} {
		f := Fact{Kind: "host", Title: title}
		if host, ok := f.RawHost(); !ok || host == "" {
			t.Fatalf("title %q lost RawHost: %q/%v", title, host, ok)
		}
	}
	for _, title := range []string{"10.0.0.5:0", "10.0.0.5:70000", "https://example.com", "example.com/path", "10.0.0.5:abc"} {
		f := Fact{Kind: "host", Title: title}
		if host, ok := f.RawHost(); ok {
			t.Fatalf("title %q returned RawHost %q", title, host)
		}
	}
}

func TestRawServiceTitleFormatsRawHostPort(t *testing.T) {
	for _, tc := range []struct {
		host, port, want string
	}{
		{"10.0.0.5", "80", "10.0.0.5:80"},
		{"Example.COM", "0443", "example.com:443"},
		{"2001:db8::1", "443", "[2001:db8::1]:443"},
		{"[2001:db8::1]", "443", "[2001:db8::1]:443"},
		{"example.com", "65535", "example.com:65535"},
	} {
		got, ok := RawServiceTitle(tc.host, tc.port)
		if !ok || got != tc.want {
			t.Errorf("RawServiceTitle(%q, %q) = %q/%v, want %q", tc.host, tc.port, got, ok, tc.want)
		}
		if _, err := ValidateFactShape("service", nil, got); err != nil {
			t.Errorf("RawServiceTitle(%q, %q) produced invalid title: %v", tc.host, tc.port, err)
		}
	}
	for _, tc := range []struct{ host, port string }{
		{"", "80"}, {"10.0.0.5", ""}, {"10.0.0.5", "0"}, {"10.0.0.5", "65536"},
		{"10.0.0.5", "http"}, {"example.com/path", "80"}, {"bad host", "80"},
	} {
		if got, ok := RawServiceTitle(tc.host, tc.port); ok {
			t.Errorf("RawServiceTitle(%q, %q) = %q, want reject", tc.host, tc.port, got)
		}
	}
}

func TestFactTitleLengthExcludesMandatoryHostPrefix(t *testing.T) {
	host := strings.Repeat("a", 40) + ".example.com:8080"
	for _, tc := range []struct {
		name  string
		kind  string
		title string
		want  int
	}{
		{"host long address short description", "host", host + " 未授权访问", 5},
		{"host without description", "host", host, 0},
		{"service long address short description", "service", host + " 后台登录页", 5},
		{"host description at the limit", "host", host + " " + strings.Repeat("字", FactTitleRunes), FactTitleRunes},
		{"note counts the whole title", "note", "标题", 2},
		{"invalid host counts the whole title", "host", "a:b:c d", 7},
	} {
		if got := FactTitleLength(tc.kind, tc.title); got != tc.want {
			t.Errorf("%s: FactTitleLength = %d, want %d", tc.name, got, tc.want)
		}
	}
}
