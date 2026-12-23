# 架构与 API

| 组件 | 职责 |
| --- | --- |
| [Go 服务端](../Program/Server/SwiftERP-Server/) | 账号与访问权限、业务校验、事务、SQLite 存储和审计 |
| [React Web](../Program/Server/SwiftERP-Server/web/) | 与服务端同源提供网页界面，使用 Cookie 会话 |
| [Tauri 桌面端](../Program/Computer/SwiftERP/) | 在 WebView 复用 React 源码，由原生宿主连接服务与管理会话 |
| [Android](../Program/Phone/Android/) 与 [iOS](../Program/Phone/iOS/) | Compose 与 SwiftUI 原生客户端，通过同一 HTTP API 工作 |

仓库收发、冲销与供应商付款由服务端处理。客户端通过请求传递业务字段和幂等键，相关库存变动、业务单据和审计在同一事务中写入。出库引用入库批次，冲销建立关联原单的反向流水。库存数量用千分位定点整数存储，通过 API 返回十进制字符串。

## HTTP API

[OpenAPI 1.6](../Program/Server/SwiftERP-Server/openapi.yaml) 是本版接口契约。接口前缀为 `/api/v1`。本机服务启动后，可用下面的接口检查服务状态和 API 版本：

```sh
curl -fsS http://127.0.0.1:8080/api/v1/health
```

Web 使用 HttpOnly 会话 Cookie，应用端使用 Bearer 会话。接口根据账号的组织和仓库权限限制数据访问。成员、角色和服务设置由 Web 管理员操作。
