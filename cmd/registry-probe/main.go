// registry-probe 执行真实注册表（import 生成的装配清单），把全部 Recipe
// dump 成 JSON：构建脚本据此决定给哪些 Subprocess 插件编 exe；Type 冲突
// 经 spi.Register 的 panic 在此构建期暴露。
package main

import (
	"encoding/json"
	"fmt"
	"os"

	_ "roomillo/internal/registry"
	"github.com/kennyzhong/roomillo-sdk/spi"
)

func main() {
	type info struct {
		Type        string `json:"type"`
		DisplayName string `json:"displayName"`
		PluginName  string `json:"pluginName"`
		FeatureName string `json:"featureName"`
		Subprocess  bool   `json:"subprocess"`
	}
	out := []info{}
	for _, r := range spi.All() {
		out = append(out, info{r.Type, r.DisplayName, r.PluginName, r.FeatureName, r.Subprocess})
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, "registry-probe:", err)
		os.Exit(1)
	}
}
