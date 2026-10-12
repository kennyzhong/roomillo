// 服务器形态入口：单一执行文件（前端经 internal/webassets 内嵌）。
// 模式即二进制——本程序就是服务器，无 -desktop 之类模式参数。
package main

import (
	"flag"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"roomillo/runtime/auth"

	_ "roomillo/internal/registry" // 注册表：import 即注册全部选中插件
	"roomillo/internal/webassets"
	"roomillo/runtime/bootstrap"
)

func main() {
	log := slog.Default()
	addr := flag.String("addr", ":8090", "监听地址")
	webDir := flag.String("web", "", "开发模式：用外部目录替代内嵌 shell（前端热更调试）")
	dynamic_ := flag.Bool("dynamic", true, "启用动态插件安装/卸载（默认开；-dynamic=false 关闭。2026-10-10 用户定调：动态才是默认形态，翻转原 D8 的 server 默认关）")
	jobsWorkers := flag.Int("jobs", 2, "宿主任务执行器并发数（0 = 不启用任务面）")
	identitySrc := flag.String("identity", "local", "身份验证源：local（免密，PC 默认）| ldap（D20）")
	ldapURL := flag.String("ldap-url", "", "LDAP 目录地址（ldap:// ldaps://）")
	ldapBindDN := flag.String("ldap-bind-dn", "", "用户 DN 模板（%s=用户名，如 cn=%s,ou=people,dc=corp,dc=org）")
	ldapStartTLS := flag.Bool("ldap-starttls", false, "bind 前升级 StartTLS")
	ldapInsecure := flag.Bool("ldap-insecure", false, "跳过 TLS 证书校验（内部自签目录）")
	flag.Parse()

	exeDir := "."
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	opts := bootstrap.Options{
		WebDir:               *webDir,
		ExeDir:               filepath.Join(exeDir, "plugins"), // Subprocess 插件 exe 旁路目录
		HostVersion:          "0.3.0-dev",
		EnableDynamicInstall: *dynamic_,
		MaxUploadBytes:       256 << 20,
		JobsWorkers:          *jobsWorkers,
	}
	if *identitySrc == "ldap" {
		src2, err := auth.NewLdapSource(*ldapURL, *ldapBindDN, *ldapStartTLS, *ldapInsecure)
		if err != nil {
			log.Error("LDAP 身份源配置错误", "err", err)
			os.Exit(2)
		}
		opts.IdentitySource = src2
		log.Info("身份源：LDAP", "url", *ldapURL)
	} else {
		log.Info("身份源：local（免密，仅用户名）")
	}
	if *dynamic_ {
		// 动态安装区与 staging 放宿主工作目录（server 形态；UserConfigDir 选型随 PC 形态落地）
		opts.DynamicDir = "installed"
	}
	handler := bootstrap.BuildHandler(log, webassets.FS(), opts)
	log.Info("server listening", "addr", *addr)
	if err := http.ListenAndServe(*addr, handler); err != nil {
		log.Error("server exited", "err", err)
		os.Exit(1)
	}
}
