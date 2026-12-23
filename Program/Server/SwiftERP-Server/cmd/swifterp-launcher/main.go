package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"swifterp/internal/launcher"
	"swifterp/internal/release"
)

func main() {
	var options launcher.Options
	executable, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	flag.StringVar(&options.State, "state", filepath.Join(filepath.Dir(executable), "data"), "运行目录")
	flag.StringVar(&options.Seed, "seed", "", "首启使用的服务端程序")
	flag.StringVar(&options.Config, "config", "", "服务配置文件位置")
	flag.StringVar(&options.ImportDB, "import-db", "", "首启时导入已有的 SQLite 数据库")
	keyFile := flag.String("public-key-file", "", "本地验证使用的更新公钥文件")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "用法: swifterp-launcher [启动器选项] [-- 服务监听选项]\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	options.ServeArgs = flag.Args()
	options.PublicKey = release.PublicKey
	if *keyFile != "" {
		if release.PublicKey != "" {
			log.Fatal("发行启动器使用内置更新公钥")
		}
		key, err := os.ReadFile(*keyFile)
		if err != nil {
			log.Fatal(err)
		}
		options.PublicKey = string(key)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := launcher.Run(ctx, options); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
