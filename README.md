# fun

基于 [fasthttp](https://github.com/valyala/fasthttp) 的单端点 RPC 框架。
业务请求统一走 `POST /cell`，按 `ServiceName.MethodName` 反射调用——不写路由、
不拼 URL、不手写客户端：服务在 Go 里声明一次，TypeScript / Go 客户端代码自动生成。

```go
type OrderSvc struct{ fun.Ctx }

func (s *OrderSvc) Create(dto CreateOrderDto) (OrderDto, error) {
    return OrderDto{Id: snowflake.Next(), Amount: "199.00"}, nil
}
```

```ts
const api = funApi.create("/api");               // 生成的客户端
const r = await api.orderSvc.create({ sku: "x", count: 2 });
if (r.status === 0) console.log(r.data.id);      // 大整数全链路不丢精度
```

## 特性

- **单端点 RPC**：`POST /cell` 一个端点承载全部业务，方法签名三选一：`error`、`(T, error)`、`(*Stream[T], error)`
- **类型即协议**：DTO 用 Go struct 声明，注册期反射校验——非法类型（float/map/any…）启动即 panic，不上生产埋雷
- **int64 精度无损**：服务端从原始字节解码 DTO，TS 客户端把超 2^53 整数解析为 BigInt——雪花 ID 全链路精确
- **依赖注入**：`fun.Wired[T]()` 单例装配，`fun:"auto"` 标签字段递归注入，`New()` 钩子里初始化连接资源
- **Guard 鉴权**：全局 + 服务级拦截器，`error` 短路，统一错误响应
- **NDJSON 流式**：`*fun.Stream[T]` 逐行推送，服务端 25s 心跳保活；TS 客户端可选原生断线重连（指数退避 + 续传游标）
- **自定义路由**：`BindRoute` 支持精确/通配符路径，覆盖健康检查、支付回调、文件上传等 RPC 之外的场景
- **CORS**：`f.CORS(origins...)` 白名单按需放行，预检 204 直答，覆盖 `/cell` 与全部自定义路由
- **客户端生成**：`GenCode` 一次产出 TS + Go 双端客户端——类型、服务方法、错误归一化、拦截器全套
- **工程化配套**：优雅停机 `Shutdown`、超时/并发/请求体上限可调、[fun-cli](https://github.com/chiyilab/fun-cli) 提供脚手架/热更新/在线 API 文档站

## 安装

要求 **Go 1.27+**：

```bash
go get github.com/chiyilab/fun@latest
```

脚手架一键起项目（推荐）：

```bash
go install github.com/chiyilab/fun-cli/cmd/fun@latest
fun new myapp && cd myapp && go mod tidy && go run .
```

## 快速开始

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
    f.Start(8080) // 阻塞监听；测试或托管场景用 go f.Start(...) + f.Shutdown(ctx)
}
```

调用验证：

```bash
curl -X POST localhost:8080/cell \
  -H 'Content-Type: application/json' \
  -d '{"serviceName":"greetSvc","methodName":"hello","data":{"name":"world"}}'
# {"data":"hello world","status":0}
```

前端对接——生成 TypeScript 客户端：

```go
fun.SetOutput("./frontend/src/api")
fun.GenCode(fun.GenTs{}) // 产物落 ./frontend/src/api/ts/
```

```ts
import api from "./api/ts/fun";
const c = api.create("/api");
const r = await c.greetSvc.hello({ name: "world" });
```

## 文档

完整手册（DTO 规则、线协议、Guard、流式、路由、客户端生成、部署与 FAQ）：
**[docs/README.zh.md](docs/README.zh.md)**

fun-cli 工具链（`fun new` / `fun gen` / `fun run` / `fun docs`）：
[github.com/chiyilab/fun-cli](https://github.com/chiyilab/fun-cli)

QQ 交流群：**605067997**
