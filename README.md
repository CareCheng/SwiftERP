# SwiftERP

SwiftERP 是面向商品、仓库与供应商结算的自托管 ERP。Go 服务端统一处理账号权限、库存过账和审计，内置 React Web 界面。Tauri 桌面端、Android 和 iOS 应用连接同一服务。

## 首版功能

- 维护商品、规格、SKU、条码、仓库及供应商档案。
- 按批次或单件序列号办理入库、出库与关联冲销，查询库存余额和流水。
- 登记供应商付款与冲销，查看库存价值、应付款和销售毛利，预览和打印入库汇总。
- 在 Web 管理成员与仓库权限。各客户端支持账户资料、验证器、恢复码和 Passkey 管理。

## Docker Compose 部署

将 [compose.yaml](compose.yaml) 和 [.env.example](.env.example) 放在同一部署目录。准备与访问地址匹配的 `tls/cert.pem` 和 `tls/key.pem`，保证容器 UID/GID `10001:10001` 可读取。首次部署时复制配置模板，然后按需要编辑 `.env` 中的镜像标签和 HTTPS 地址。

```sh
cp .env.example .env
docker compose -p swifterp up -d --wait
docker compose -p swifterp logs swifterp
```

默认从本机访问 `https://127.0.0.1:8443`。使用启动日志中的一次性设置密钥创建管理员。Compose 的 `data` 卷挂载到 `/var/lib/swifterp`，保存数据库、配置及更新状态。证书以只读方式单独挂载。从其他设备访问、挂载配置和备份见 [Docker Compose 指南](Docs/服务端与Web.md#使用-docker-compose)。

## 二进制部署与源码构建

- [服务端与 Web](Docs/服务端与Web.md)提供二进制部署、从源码构建及更新步骤。
- [客户端构建](Docs/客户端构建.md)提供桌面端、Android 和 iOS 的构建命令。首次打开时输入服务端地址后登录。

[系统架构与 API](Docs/架构与API.md)介绍多端分工、库存过账及接口入口。[发布候选](Docs/发布候选.md)提供 GitHub 构建产物的获取和校验说明。

## 许可证

SwiftERP 以 [Apache License 2.0](LICENSE)（`Apache-2.0`）发布。随源码分发的第三方文件适用各自的[许可证](Docs/第三方声明.md)。
