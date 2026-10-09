package manifest

import "testing"

func TestParseStrictAndValidate(t *testing.T) {
	ok := `{"type":"demo_app","display_name":"演示","version":"0.1.0","manifest_version":1,
		"backend":"none","www":"www","signature":null}`
	m, err := Parse([]byte(ok))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Validate("windows", nil); err != nil {
		t.Fatal(err)
	}
	if m.RequiresExe() || m.Backend != BackendNone {
		t.Fatalf("backend 应归一为 none: %+v", m)
	}

	// 未知字段拒绝
	if _, err := Parse([]byte(`{"type":"a","method":"dispatch","manifest_version":1}`)); err == nil {
		t.Fatal("未知字段应拒绝")
	}
	// signature 非 null 拒绝（检查在 Validate 层）
	if m, err := Parse([]byte(`{"type":"a","display_name":"x","version":"1","manifest_version":1,"www":"w","signature":{"k":"v"}}`)); err != nil {
		t.Fatal(err)
	} else if err := m.Validate("windows", nil); err == nil {
		t.Fatal("signature 非 null 应拒绝")
	}
	// type 规则（Validate 层）
	if _, err := parseAndValidate(t, `{"type":"Bad","display_name":"x","version":"1","manifest_version":1}`, "windows", nil); err == nil {
		t.Fatal("type 大写应拒绝")
	}
	// subprocess 缺入口
	sub := `{"type":"a","display_name":"x","version":"1","manifest_version":1,"backend":"subprocess","entrypoints":{"linux":"p"}}`
	if _, err := Parse([]byte(sub)); err != nil {
		t.Fatal(err)
	}
	if _, err := parseAndValidate(t, sub, "windows", nil); err == nil {
		t.Fatal("windows 缺入口应拒绝")
	}
	// 未知 backend（无 resolver）
	bad := `{"type":"a","display_name":"x","version":"1","manifest_version":1,"backend":"nope","www":"w"}`
	if _, err := parseAndValidate(t, bad, "windows", nil); err == nil {
		t.Fatal("未知 backend 无 resolver 应拒绝")
	}
	// 未知 backend = 内置引擎名（resolver 认可）
	if _, err := parseAndValidate(t, bad, "windows", func(s string) bool { return s == "nope" }); err != nil {
		t.Fatalf("resolver 认可的内置引擎应通过: %v", err)
	}
	// none 无 www
	noWWW := `{"type":"a","display_name":"x","version":"1","manifest_version":1,"backend":"none"}`
	if _, err := parseAndValidate(t, noWWW, "windows", nil); err == nil {
		t.Fatal("none 无 www 应拒绝")
	}
	// upstream 缺 URL
	up := `{"type":"a","display_name":"x","version":"1","manifest_version":1,"backend":"upstream"}`
	if _, err := parseAndValidate(t, up, "windows", nil); err == nil {
		t.Fatal("upstream 缺 URL 应拒绝")
	}
}

func parseAndValidate(t *testing.T, data, goos string, resolver func(string) bool) (*Manifest, error) {
	t.Helper()
	m, err := Parse([]byte(data))
	if err != nil {
		return nil, err
	}
	return m, m.Validate(goos, resolver)
}
