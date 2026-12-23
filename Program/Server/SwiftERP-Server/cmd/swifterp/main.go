package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
	"swifterp/internal/erp"
	"swifterp/internal/serverconfig"
	"swifterp/web"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	command := "serve"
	if len(args) != 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		executable = resolved
	}
	binDir := filepath.Dir(executable)
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	anchor := flags.String("config", filepath.Join(binDir, "data", "server.json"), "服务配置文件位置")
	dbPath := flags.String("db", "", "覆盖配置中的 SQLite 路径")
	switch command {
	case "init", "recover":
		company := flags.String("org", "", "组织名称")
		zone := flags.String("timezone", "Asia/Shanghai", "组织 IANA 时区")
		user := flags.String("user", "", "管理员账号")
		if err := parse(flags, args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if *dbPath == "" {
			store, err := loadConfig(*anchor)
			if err != nil {
				return err
			}
			*dbPath = store.Config().Database
		}
		password, err := readPassword(os.Stdin)
		if err != nil {
			return err
		}
		db, err := erp.Open(*dbPath)
		if err != nil {
			return err
		}
		defer db.Close()
		if command == "recover" {
			return erp.RecoverAdministrator(context.Background(), db, *user, password)
		}
		if err := erp.Bootstrap(context.Background(), db, *company, *zone, *user, password); err != nil {
			return err
		}
		return serverconfig.RemoveSetupKey(serverconfig.SetupPath(*dbPath))
	case "serve":
		return serve(flags, args, binDir, anchor, dbPath)
	default:
		return fmt.Errorf("未知命令 %q，支持 serve、init、recover", command)
	}
}

func parse(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("未知参数 %q", flags.Arg(0))
	}
	return nil
}

func loadConfig(path string) (*serverconfig.Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return serverconfig.Open(path)
}

func readPassword(input *os.File) (string, error) {
	if term.IsTerminal(int(input.Fd())) {
		fmt.Fprint(os.Stderr, "管理员密码：")
		inputPassword, err := term.ReadPassword(int(input.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(inputPassword), err
	}
	value, err := bufio.NewReader(io.LimitReader(input, 131)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSuffix(value, "\n"), "\r"), nil
}

func serve(flags *flag.FlagSet, args []string, binDir string, anchor, dbPath *string) error {
	addr := flags.String("listen", "", "覆盖监听地址")
	webDir := flags.String("web", "", "覆盖自动发现的 React 静态构建目录")
	origin := flags.String("origin", "", "覆盖浏览器来源，例如 https://erp.example.com")
	flags.String("tls-cert", "", "覆盖 TLS 证书")
	flags.String("tls-key", "", "覆盖 TLS 私钥")
	androidCerts := flags.String("passkey-android-certificates", os.Getenv("SWIFTERP_PASSKEY_ANDROID_CERTIFICATES"), "Android 发布证书 SHA-256 指纹，逗号分隔")
	appleApps := flags.String("passkey-apple-apps", os.Getenv("SWIFTERP_PASSKEY_APPLE_APPS"), "Apple Team ID.Bundle ID，逗号分隔")
	dev := flags.Bool("dev-http", false, "覆盖环回明文开发模式")
	if err := parse(flags, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	store, err := loadConfig(*anchor)
	if err != nil {
		return err
	}
	config := store.Config()
	var overrideErr error
	overrides := map[string]*string{"db": &config.Database, "tls-cert": &config.TLSCert, "tls-key": &config.TLSKey}
	flags.Visit(func(f *flag.Flag) {
		target := overrides[f.Name]
		if target == nil || overrideErr != nil {
			return
		}
		value := f.Value.String()
		if value != "" {
			value, overrideErr = filepath.Abs(value)
		}
		*target = value
	})
	if overrideErr != nil {
		return overrideErr
	}
	if *addr != "" {
		config.Listen = *addr
	}
	if *origin != "" {
		config.Origin = *origin
		config.DevHTTP = strings.HasPrefix(*origin, "http://")
	}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "dev-http" {
			config.DevHTTP = *dev
		}
	})
	if config.Database == "" {
		return errors.New("数据库路径不能为空")
	}
	browserOrigin, err := config.BrowserOrigin()
	if err != nil {
		return err
	}
	assets, directory, cleanup, err := loadWeb(*webDir, binDir)
	if err != nil {
		return err
	}
	defer cleanup()

	listener, err := net.Listen("tcp", config.Listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := store.Start(config, directory); err != nil {
		return err
	}
	db, err := erp.Open(config.Database)
	if err != nil {
		return err
	}
	defer db.Close()
	initialized, err := erp.Initialized(context.Background(), db)
	if err != nil {
		return err
	}
	setupPath := serverconfig.SetupPath(config.Database)
	var enrolled bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM account_totp)").Scan(&enrolled); err != nil {
		return err
	}
	key, err := serverconfig.AccountKey(config.Database+".account-key", !enrolled)
	if err != nil {
		return fmt.Errorf("读取账户密钥: %w", err)
	}
	origins, android, apple, err := serverconfig.PasskeyAssociations(*androidCerts, *appleApps)
	if err != nil {
		return err
	}
	options := erp.ServerOptions{Web: assets, WebPath: directory, Settings: store, AccountKey: key,
		AndroidOrigins: origins, AssetLinks: android, AppleAssociation: apple}
	if !initialized {
		options.SetupKey, err = serverconfig.SetupKey(setupPath)
		if err != nil {
			return err
		}
		options.FinishSetup = func() error { return serverconfig.RemoveSetupKey(setupPath) }
		fmt.Fprintf(os.Stderr, "首次设置密钥：%s\n", options.SetupKey)
	} else if err := serverconfig.RemoveSetupKey(setupPath); err != nil {
		log.Printf("清理首次设置密钥: %v", err)
	}
	server := &http.Server{
		Addr: config.Listen, Handler: erp.NewHandler(db, browserOrigin, !config.DevHTTP, options),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: time.Minute,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(deadline)
	}()
	log.Printf("SwiftERP %s，监听 %s", browserOrigin, config.Listen)
	if config.TLSCert != "" {
		err = server.ServeTLS(listener, config.TLSCert, config.TLSKey)
	} else {
		err = server.Serve(listener)
	}
	stop()
	<-shutdownDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func loadWeb(explicit, binDir string) (fs.FS, string, func(), error) {
	if explicit != "" {
		return openWeb(explicit)
	}
	if assets := web.Embedded(); assets != nil {
		return assets, "", func() {}, nil
	}
	for _, directory := range []string{filepath.Join(binDir, "web"), filepath.Join(binDir, "web", "dist"), "web/dist", "web"} {
		assets, path, close, err := openWeb(directory)
		if err == nil {
			return assets, path, close, nil
		}
	}
	return nil, "", nil, errors.New("未找到已编译的 Web 前端，请将构建产物放在程序旁的 web/ 或使用嵌入版")
}

func openWeb(directory string) (fs.FS, string, func(), error) {
	directory, err := filepath.Abs(directory)
	if err != nil {
		return nil, "", nil, err
	}
	directory, err = filepath.EvalSymlinks(directory)
	if err != nil {
		return nil, "", nil, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, "", nil, err
	}
	index, indexErr := root.Stat("index.html")
	assets, assetsErr := root.Stat("assets")
	if indexErr != nil || assetsErr != nil || !index.Mode().IsRegular() || !assets.IsDir() {
		root.Close()
		return nil, "", nil, fmt.Errorf("%s 缺少构建产物 index.html 或 assets/", directory)
	}
	return root.FS(), directory, func() { root.Close() }, nil
}
