# 服务端与 Web

## 使用二进制包

按操作系统和架构下载 [Release 附件](发布候选.md)。解压后将 `swifterp-launcher` 和 `swifterp` 放在同一目录。Windows 使用对应的 `.exe` 文件。

```sh
./swifterp-launcher
```

打开 `http://127.0.0.1:8080`，从启动控制台复制一次性设置密钥并设置管理员密码。服务和 Web 静态资源随同一程序交付。默认运行状态保存在启动器旁的 `data/`，可用 `-state` 指定专用目录。Windows 将专用状态目录限制为运行服务的账户及系统账户。接管既有目录时，应预先为该目录设置相同范围的 NTFS 权限。

现有独立运行的实例先停服并备份 SQLite、同名的 `.account-key` 和生效配置。从同一 schema 的发布包启动并导入原库。新状态目录保留独立副本。

```sh
./swifterp-launcher -state /srv/swifterp -config /path/to/server.json -import-db /path/to/swifterp.sqlite3
```

桌面及移动端通过可达的 HTTPS 地址连接。反向代理在同源提供页面和 API，保留浏览器的 `Origin`。可让代理在本机接收请求并转发到默认环回监听地址。

```sh
./swifterp-launcher -- -origin https://erp.example.com
```

## 使用 Docker Compose

从同一 Release 取出 `compose.yaml`。镜像地址为 `ghcr.io/carecheng/swifterp-server`，支持 Linux amd64 和 arm64。设置 `SWIFTERP_IMAGE` 为本次 Release 的准确镜像标签，稳定通道也可使用 `:stable`。

在 `compose.yaml` 旁准备 `tls/cert.pem` 和 `tls/key.pem`，授予容器 UID 10001 读取权限。给 Compose 设置实际对外 HTTPS 地址，默认为宿主环回地址发布 8443。连接其他设备时，用 `SWIFTERP_BIND` 指定可达的监听地址，并让 `SWIFTERP_ORIGIN` 与用户实际访问的域名及端口一致。

```sh
export SWIFTERP_IMAGE=ghcr.io/carecheng/swifterp-server:stable
export SWIFTERP_ORIGIN=https://erp.example.com:8443
export SWIFTERP_BIND=0.0.0.0
docker compose up -d --wait
docker compose logs swifterp
```

首次运行的日志包含设置密钥。保留 Compose 的 `data` 命名卷。容器重新创建后，启动器从卷恢复已经启用的版本。需要更新基础镜像、运行库或启动器时，更新 `SWIFTERP_IMAGE` 后执行 `docker compose pull` 和 `docker compose up -d --wait`。应用进程继续从卷中的已验证版本启动。

## 更新应用

Web 系统管理员进入「系统管理 → 服务端配置 → 服务端更新」，检查稳定版或发布候选，核对日志和完整升级路线，再确认安装。直接二进制和容器部署使用同一流程。容器内应用更新只替换服务进程，原容器和卷继续使用。

启动器在停写前完成包签名和摘要校验。服务停止后，使用 SQLite 一致性快照，逐段启动并核对预期程序版本和数据库结构。失败时在最近通过验证的版本上恢复服务。可重新检查并从该版本继续。故障详情记录在启动器日志中。

停机备份应包含整个专用运行目录以及外置配置和证书。需要手动恢复时，先停止服务，恢复相互匹配的程序、数据库、账户密钥及更新状态。恢复更早的业务库前，核对恢复点之后的业务写入。

## 从源码构建

在服务端目录使用 Go 1.27.2 和 Node.js 24。

```sh
cd Program/Server/SwiftERP-Server
npm --prefix web ci
npm --prefix web run build
CGO_ENABLED=0 go build -o bin/swifterp ./cmd/swifterp
CGO_ENABLED=0 go build -o bin/swifterp-launcher ./cmd/swifterp-launcher
./bin/swifterp-launcher
go test -race ./...
go vet ./...
```

源码构建可以验证启动器和业务。官方在线更新使用随 GitHub 发行包内置的公钥。接口见 [OpenAPI](../Program/Server/SwiftERP-Server/openapi.yaml)。
