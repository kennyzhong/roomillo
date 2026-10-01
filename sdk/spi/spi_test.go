package spi_test

// spi 是分工模式的接入契约：Register/All/NewProvider 的行为规格。

import (
	"fmt"
	"strings"
	"testing"

	"roomillo/sdk/spi"
	"roomillo/sdk/types"
)

type stubPlugin struct{ name string }

func (p *stubPlugin) Name() string                   { return p.name }
func (p *stubPlugin) Init(_ types.RoomContext) error { return nil }
func (p *stubPlugin) Close() error                   { return nil }

type stubFeature struct{ name string }

func (f *stubFeature) Name() string                                               { return f.name }
func (f *stubFeature) Requires() []string                                         { return nil }
func (f *stubFeature) Init(_ types.RoomContext, _ map[string]types.Plugin) error  { return nil }
func (f *stubFeature) Handle(_ string, _ types.Envelope) (*types.Envelope, error) { return nil, nil }
func (f *stubFeature) Close() error                                               { return nil }

func TestRegisterAllProvider(t *testing.T) {
	spi.Register(spi.Recipe{
		Type: "b-type", PluginName: "b-plugin", FeatureName: "b-feature",
		NewPlugin:  func() (types.Plugin, error) { return &stubPlugin{name: "b-plugin"}, nil },
		NewFeature: func() types.Feature { return &stubFeature{name: "b-feature"} },
	})
	spi.Register(spi.Recipe{
		Type: "a-type", PluginName: "a-plugin", FeatureName: "a-feature",
		NewPlugin:  func() (types.Plugin, error) { return &stubPlugin{name: "a-plugin"}, nil },
		NewFeature: func() types.Feature { return &stubFeature{name: "a-feature"} },
	})

	// 重复 Type 直接 panic——Type 冲突必须在构建期（registry-probe）暴露
	func() {
		defer func() {
			r := recover()
			if r == nil || !strings.Contains(fmt.Sprint(r), "a-type") {
				t.Fatalf("重复 Type 应 panic，got %v", r)
			}
		}()
		spi.Register(spi.Recipe{
			Type: "a-type", PluginName: "evil", FeatureName: "evil",
			NewPlugin: func() (types.Plugin, error) { return &stubPlugin{name: "evil"}, nil },
		})
	}()

	all := spi.All()
	if len(all) < 2 {
		t.Fatalf("want >= 2 recipes, got %d", len(all))
	}
	// 排序稳定：a 在 b 前
	if all[0].Type != "a-type" {
		t.Fatalf("recipes not sorted: %+v", all)
	}
	// 冲突注册者未进入注册表
	for _, r := range all {
		if r.PluginName == "evil" {
			t.Fatal("duplicate type entered registry")
		}
	}

	// Provider 按插件名实例化
	p, err := spi.NewProvider().Instantiate("a-plugin")
	if err != nil || p.Name() != "a-plugin" {
		t.Fatalf("bad instantiate: %v %v", p, err)
	}
	if _, err := spi.NewProvider().Instantiate("nope"); err == nil {
		t.Fatal("unknown plugin accepted")
	}
}
