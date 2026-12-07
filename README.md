# fun

[![Go Version](https://img.shields.io/badge/Go-1.27%2B-00ADD8?style=flat-square&logo=go)](https://go.dev/)
[![Go Reference](https://pkg.go.dev/badge/github.com/chiyilab/fun.svg)](https://pkg.go.dev/github.com/chiyilab/fun)
[![Release](https://img.shields.io/github/v/release/chiyilab/fun?style=flat-square)](https://github.com/chiyilab/fun/releases)

基于 [fasthttp](https://github.com/valyala/fasthttp) 的极简、强类型单端点 RPC 框架。

业务请求统一走 `POST /cell`，按 `serviceName.methodName` 自动分发——**不写路由、不拼 URL、不手写客户端**。你在 Go 中声明一次服务与 DTO，即可自动生成 **TypeScript** 与 **Go** 双端强类型客户端。

[快速开始](#快速开始) · [完整使用手册](docs/README.zh.md) · [fun-cli 工具链](https://github.com/chiyilab/fun-cli) · [更新日志](docs/README.zh.md#20-版本沿革)

---

## 一眼看懂

```mermaid
flowchart LR
    A["Go 服务定义<br/>Struct + 方法签名 + DTO"] -->|"BindService"| B["fun 服务端<br/>POST /cell · Guard · DI · NDJSON"]
    A -->|"GenCode / fun gen"| C["自动生成强类型客户端<br/>TypeScript & Go"]
    C -->|"类型安全调用 & Lossless JSON"| B
```

<table>
<tr>
<th>服务端（Go）</th>
<th>客户端（TypeScript，自动生成）</th>
</tr>
<tr>
<td>

```go
type OrderSvc struct{ fun.Ctx }

func (s *OrderSvc) Create(dto CreateOrderDto) (OrderDto, error) {
    return OrderDto{
        Id:     snowflake.Next(), // int64 雪花 ID
        Amount: "199.00",         // 金额用 string 保精度
    }, nil
}
```

</td>
<td>

```ts
const api = funApi.create("/api");
const r = await api.orderSvc.create({ sku: "x", count: 2 });

if (r.status === 0) {
    // 超 2^53 的整数自动解析为 BigInt，全链路无损
    console.log(r.data.id);
}
```

</td>
</tr>
</table>

---

## 核心特性

| 维度 | 特性说明 |
|---|---|
| **单端点 RPC** | 全部业务走 `POST /cell`，方法签名支持三种形态：`error`、`(T, error)`、`(*fun.Stream[T], error)`。 |
| **类型即协议** | DTO 使用 Go struct 声明，注册期递归校验；禁用 `int`、`float`、`map`、`any` 等不确定类型，问题暴露在启动时。 |
| **int64 全链路无损** | 服务端从原始 JSON 字节直接解码（基于 `encoding/json/v2`），TS 客户端自动将超 `2^53` 整数解析为 `BigInt`。 |
| **轻量依赖注入** | `fun.Wired[T]()` 管理单例，服务字段自动装配，`Box` 内部通过 `` `fun:"auto"` `` 按需递归注入，支持 `New()` 初始化钩子。 |
| **Guard 鉴权拦截** | 支持全局与服务级 Guard 链，返回 `error` 自动短路并返回统一错误信封（`fun.Error(code, msg)`）。 |
| **NDJSON 流式推送** | 返回 `*fun.Stream[T]` 即成流式端点，内置 25s 空闲心跳保活；TS 客户端支持指数退避重连与空闲看门狗。 |
| **自定义路由与 CORS** | `BindRoute` 支持精确与通配符路径（`/prefix/*`），满足健康检查、回调、上传等需求；`CORS` 支持来源白名单。 |
| **双端代码生成** | `GenCode` 一键产出 TS / Go 客户端（含类型、枚举、拦截器与错误归一化），支持 `BindServiceForGen` 免库生成。 |
| **工程化配套** | 支持优雅停机 `Shutdown`、请求体/并发/超时配置，配合 [fun-cli](https://github.com/chiyilab/fun-cli) 提供脚手架、热更新与在线 API 文档站。 |

---

## 安装

要求 **Go 1.27** 或更高版本：

```bash
go get github.com/chiyilab/fun@latest
```

推荐使用 [fun-cli](https://github.com/chiyilab/fun-cli) 脚手架快速初始化项目：

```bash
go install github.com/chiyilab/fun-cli/cmd/fun@latest
fun new myapp && cd myapp && go mod tidy && go run .
```

---

## 快速开始

### 1. 编写并启动服务

```go
package main

import "github.com/chiyilab/fun"

type HelloDto struct {
	Name string
}

type GreetSvc struct{ fun.Ctx }

func (s *GreetSvc) Hello(dto HelloDto) (string, error) {
	return "hello " + dto.Name, nil
}

func main() {
	f := fun.GetFun()
	if err := f.BindService(&GreetSvc{}); err != nil {
		panic(err)
	}
	f.Start(8080) // 阻塞监听；测试或托管场景可用 go f.Start(...) + f.Shutdown(ctx)
}
```

### 2. 验证 RPC 调用

```bash
curl -X POST http://localhost:8080/cell \
  -H 'Content-Type: application/json' \
  -d '{"serviceName":"greetSvc","methodName":"hello","data":{"name":"world"}}'
# {"data":"hello world","status":0}
```

### 3. 生成并调用 TypeScript 客户端

推荐使用 `fun gen ts` 命令自动扫描生成，也可通过代码生成入口产出：

```go
// 使用 BindServiceForGen 仅收集元信息，无需启动数据库等依赖
f := fun.New()
f.BindServiceForGen(&GreetSvc{})

fun.SetOutput("./frontend/src/api")
fun.GenCode(fun.GenTs{}) // 产物输出到 ./frontend/src/api/ts/
```

前端调用：

```ts
import api from "./api/ts/fun";

const client = api.create("/api");
const res = await client.greetSvc.hello({ name: "world" });
if (res.status === 0) {
	console.log(res.data); // "hello world"
}
```

---

## 文档导航

完整手册见 **[docs/README.zh.md](docs/README.zh.md)**，常用章节直达：

| 主题 | 内容概览 |
|---|---|
| [服务与 DTO 规范](docs/README.zh.md#2-服务定义与方法签名) | 方法签名约束、DTO 支持/禁用类型、必传与可空字段、枚举 |
| [上下文与依赖注入](docs/README.zh.md#5-请求上下文-ctx) | `fun.Ctx` 用法、真实 IP 解析、`Wired[T]` 与 `New()` 生命周期 |
| [鉴权与错误处理](docs/README.zh.md#7-guard-鉴权) | 全局/服务级 Guard、`Result` 状态码规范、线协议与精度保障 |
| [流式推送与自定义路由](docs/README.zh.md#10-流式响应ndjson) | `*fun.Stream[T]` 心跳与清理、`BindRoute` 通配路由、大文件上传 |
| [TS / Go 客户端](docs/README.zh.md#15-typescript-客户端) | 拦截器、AbortSignal、流式重连看门狗、`StreamWithContext` |
| [CLI、部署与 FAQ](docs/README.zh.md#17-fun-cli-工具链) | `fun-cli` 命令、Vite/Nginx 反代配置、常见问题排查 |

---

## 生态与交流

- **配套 CLI**：[github.com/chiyilab/fun-cli](https://github.com/chiyilab/fun-cli)（提供 `fun new` / `fun gen` / `fun run` / `fun docs`）
- **QQ 交流群**：`605067997`
