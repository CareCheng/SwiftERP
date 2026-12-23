# 服务端与 Web

## 安装与构建

使用 Go 1.27.2、Node.js 24 和 npm。在克隆后的仓库根执行以下命令，生成内置静态 Web 的服务端程序。

```sh
cd Program/Server/SwiftERP-Server
npm --prefix web ci
npm --prefix web run build
CGO_ENABLED=0 go build -tags embed -o bin/swifterp ./cmd/swifterp
./bin/swifterp
```

也可将静态页面放在二进制同级的 `web/` 目录，随服务一起交付。

```sh
CGO_ENABLED=0 go build -o bin/external/swifterp ./cmd/swifterp
mkdir -p bin/external/web
cp -R web/dist/. bin/external/web/
./bin/external/swifterp
```

两种构建方式各自在程序旁的 `data/` 保存默认配置和 SQLite 数据。用 `-config` 和 `-db` 可指定配置和数据库路径。更换数据目录前先停止服务并备份。

## 初始化与接入

浏览器访问 `http://127.0.0.1:8080`。首次设置页预填组织名和管理员账号，输入服务端控制台显示的一次性设置密钥，并为管理员设置 12 到 128 字节的密码。创建完成后登录，可在系统管理中设置组织、成员权限和服务地址。

桌面及移动正式构建使用可达的 HTTPS 地址。以反向代理终止 TLS 为例，代理将页面、静态资源和 API 转发到服务监听地址，并保留浏览器的原始 `Origin`。首次启动传入用户访问的 HTTPS origin。可在「系统管理 → 服务端配置」保存访问地址，重启后生效。Passkey 使用该地址的主机名。

```sh
./bin/swifterp serve -origin https://erp.example.com
```

本版本使用 SQLite schema 6。遇到结构版本不符时，使用新的数据库路径启动。备份时先停止服务，再一并保存数据库、同名的 `.account-key` 文件、服务配置及配置定位文件（若存在）。

## 验证

在服务端目录运行以下命令。竞态检测需要启用 CGO 并安装 C 编译器。

```sh
go test -race ./...
go vet ./...
```

接口定义见 [OpenAPI](../Program/Server/SwiftERP-Server/openapi.yaml)。
