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

从仓库根获取 [compose.yaml](../compose.yaml) 和 [.env.example](../.env.example)，也可以从所选 Release 获取对应的 `compose.yaml`。镜像 `ghcr.io/carecheng/swifterp-server` 支持 Linux AMD64 和 ARM64。首次部署时把 `.env.example` 复制为 `.env`，将 `SWIFTERP_IMAGE` 设为所选 Release 的镜像标签。选择稳定通道时也可使用已发布的 `:stable`。

在 `compose.yaml` 旁准备 `tls/cert.pem` 和 `tls/key.pem`，确保容器 UID/GID `10001:10001` 能进入目录并读取证书和私钥。在 `.env` 中设置 `SWIFTERP_ORIGIN` 为实际 HTTPS 访问地址，证书须与该地址的主机名或 IP 匹配。默认仅通过宿主环回地址发布 `8443`。供其他设备使用时，修改 `SWIFTERP_BIND` 为宿主机可达的监听地址，按需调整 `SWIFTERP_PORT`。

```sh
docker compose -p swifterp up -d --wait
docker compose -p swifterp logs swifterp
```

首次运行的日志包含设置密钥。部署使用以下挂载。

| 容器路径 | 默认挂载 | 内容 |
| --- | --- | --- |
| `/var/lib/swifterp` | 可读写的 `data` 命名卷 | SQLite 数据、账户密钥、配置、已启用程序和回滚状态 |
| `/run/swifterp-tls` | 只读的 `./tls`，可用 `SWIFTERP_TLS_DIR` 自定义 | `cert.pem` 和 `key.pem` |
| `/tmp` | 临时 `tmpfs` | 运行时临时文件 |

重建容器时沿用同一个 Compose 项目名和数据卷。备份时在服务停止后复制整个 `data` 卷，同时保存 `.env` 和 TLS 文件。需要更新基础镜像、运行库或启动器时，修改 `.env` 中的 `SWIFTERP_IMAGE`，执行 `docker compose -p swifterp pull` 和 `docker compose -p swifterp up -d --wait`。应用进程继续从卷中的已验证版本启动。

## 更新应用

Web 系统管理员进入「系统管理 → 服务端配置 → 关于」。首次打开此页或切换更新渠道时会自动检查，也可手动重试。发现新版本时，核对更新日志及所需的中间版本，再确认安装。正式包默认检查稳定版，候选包默认检查候选及正式版。直接二进制和容器部署使用同一流程，官方包内置更新验证公钥。容器内应用更新只替换服务进程，原容器和卷继续使用。

从 `v0.1.2-rc.1` 或 `v0.1.2-rc.2` 接入新更新索引时，先停服并备份整个状态目录或数据卷。二进制部署更换为 `v0.1.2-rc.3` 或后续版本的启动器，Docker 更换成相应镜像并保留原 `data` 卷。从 Web 选择发布候选，确认应用更新。旧实例的业务数据会随升级保留。

启动器在停写前完成包签名和摘要校验。服务停止后，使用 SQLite 一致性快照，逐段启动并核对预期程序版本和数据库结构。失败时在最近通过验证的版本上恢复服务。可重新检查并从该版本继续。故障详情记录在启动器日志中。

桌面端、Android 和 iOS 的更新提示只读取 `client-updates.json`，提示条和更新图标不会打断当前业务。桌面端点击更新图标后查看日志并打开 GitHub Release，下载当前平台的完整安装包后手动替换。移动端在「关于 SwiftERP」查看日志并按 Release 附件安装。服务端 Web 更新仍下载签名的全量服务端归档，不使用补丁包。

停机备份应包含整个专用运行目录以及外置配置和证书。需要手动恢复时，先停止服务，恢复相互匹配的程序、数据库、账户密钥及更新状态。恢复更早的业务库前，核对恢复点之后的业务写入。

## 内网部署与恢复

客户端可直接连接局域网固定地址。证书域名或 IP 与实际地址匹配，安装由各设备信任的证书。移动端按系统提示允许访问本地网络。登录并完成首次数据下载后，设备可在断网时录入出入库、生产领料与完工单，联网后由服务端过账。

升级到支持生产作业的客户端前，将服务端升级到 SQLite schema 8 和同步版本 2。启动器会迁移备份副本并检查目标进程。手动验证时先复制数据库、账户密钥和配置，在隔离副本上按实际库版本运行 `swifterp migrate -from 7 -db <副本路径>`，然后核对单据、来源和库存。新版客户端首连重新下载缓存，仍可同步原队列。

从旧业务备份恢复时，停服后先将备份副本迁移到目标版本，再在待接管的数据库执行 `swifterp sync-reset -db <恢复后的数据库路径>`。它改变同步历史并吊销恢复库的会话。启用恢复库后，客户端重新登录和下载缓存。队列针对旧历史的单据进入待处理，现场按备份时间、实际出入和服务端原单核对再提交。

## 批次库存和生产作业

1. 在商品档案把相关规格所在商品设为原材料或成品。入库时可填写实物批次号。相同仓库、SKU 和批次号在库存合并显示，点批次号可逐项查看入库单和 SN。
2. 从出入库单据打开「生产领料」，选择成品 SKU、领料仓库和原材料来源，确认实际数量后提交。
3. 打开领料单选择「完工入库」，填写成品数量、批次号和整单加工费。完工入库后从成品库存发起销售出库。原料采购价齐备时，服务端自动核算成品和销售成本。
4. 桌面和移动端离线时可从「数据同步」为待同步领料登记完工。连接恢复后查询两张单据的过账结果。若需更正成品数量或加工费，先冲销使用该成品的出库，再冲销完工并重新登记。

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
