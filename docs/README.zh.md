[English README](../README.md) · **简体中文手册**

# fun 使用手册

> [!NOTE]
> - **适用版本**：`v1.6.1+`（要求 **Go 1.27** 或更高版本）
> - **Module 路径**：`github.com/chiyilab/fun`
> - **历史路径**：`github.com/chiyiyilab/fun`（v1.4.4–v1.6.0）与 `github.com/cyi-cc/fun`（≤ v1.4.3）经 GitHub 重定向仍可拉取，新项目请直接使用当前路径。

`fun` 是基于 [fasthttp](https://github.com/valyala/fasthttp) 的单端点 RPC 框架：全部业务调用统一走 `POST /cell`，按 `serviceName.methodName` 反射分发。你只需在 Go 中声明一次服务与 DTO 签名，框架即自动完成参数校验、依赖注入、鉴权拦截、NDJSON 流式推送，并生成 **TypeScript / Go** 双端强类型客户端。

---

## 目录

| 基础入门 | 核心机制 | 进阶能力 | 客户端与工具链 | 运维与参考 |
|---|---|---|---|---|
| 1. [安装与快速开始](#1-安装与快速开始) | 5. [请求上下文 Ctx](#5-请求上下文-ctx) | 10. [流式响应（NDJSON）](#10-流式响应ndjson) | 15. [TypeScript 客户端](#15-typescript-客户端) | 18. [部署建议](#18-部署建议) |
| 2. [服务定义与方法签名](#2-服务定义与方法签名) | 6. [依赖注入（Wired / Box）](#6-依赖注入wired--box) | 11. [自定义路由](#11-自定义路由) | 16. [Go 客户端](#16-go-客户端) | 19. [FAQ / 常见问题](#19-faq--常见问题) |
| 3. [DTO 类型系统](#3-dto-类型系统) | 7. [Guard 鉴权](#7-guard-鉴权) | 12. [CORS 跨域](#12-cors-跨域) | 17. [fun-cli 工具链](#17-fun-cli-工具链) | 20. [版本沿革](#20-版本沿革) |
| 4. [枚举](#4-枚举) | 8. [统一响应 Result 与错误处理](#8-统一响应-result-与错误处理) | 13. [服务器配置与生命周期](#13-服务器配置与生命周期) | | |
| | 9. [线协议与精度细节](#9-线协议与精度细节) | 14. [日志](#14-日志) | | |

---

## 1. 安装与快速开始

### 安装

要求 **Go 1.27** 或更高版本：

```bash
go get github.com/chiyilab/fun@latest
```

也可以直接用配套脚手架创建完整项目（包含代码生成、热更新与在线文档站约定）：

```bash
go install github.com/chiyilab/fun-cli/cmd/fun@latest
fun new myapp && cd myapp && go mod tidy && go run .
```

### 最小可运行服务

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
	f.Start(8080)
}
```

### 验证调用

```bash
curl -X POST http://localhost:8080/cell \
  -H 'Content-Type: application/json' \
  -d '{"serviceName":"greetSvc","methodName":"hello","data":{"name":"world"}}'
# {"data":"hello world","status":0}
```

**要点速览：**

- `serviceName` 与 `methodName` 的首字母大小写不敏感，服务端统一按首字母大写匹配导出方法。
- 响应对象的所有键会递归转为首字母小写（camelCase），贴合前端习惯。
- 非 `/cell` 且未匹配自定义路由的路径返回 `404`；`/cell` 仅接受 `POST`，其余 HTTP 方法返回 `405`。

### 请求处理链路

```mermaid
flowchart TD
    Req["HTTP 请求"] --> CORS{"启用 CORS?"}
    CORS -->|"OPTIONS 预检"| Pre["204 直答"]
    CORS -->|"继续"| Route{"路径匹配"}
    Route -->|"/cell (POST)"| GlobalG["全局 Guard 链<br/>(BindGuard 注册序)"]
    Route -->|"自定义路由 (BindRoute)"| RouteG["路由级 Guard 链"]
    Route -->|"未命中"| NotFound["404"]
    GlobalG -->|"error 短路"| ErrResp["统一 Result 错误响应"]
    GlobalG -->|"nil"| SvcG["服务级 Guard 链<br/>(BindService 注册序)"]
    SvcG -->|"error 短路"| ErrResp
    SvcG -->|"nil"| DTO["DTO 必传校验与原始字节解码"]
    DTO -->|"校验失败"| ErrResp
    DTO -->|"通过"| Method["执行服务方法"]
    Method -->|"普通响应"| Result["Result 信封 (camelCase 序列化)"]
    Method -->|"Stream[T]"| NDJSON["NDJSON 流式推送 + 25s 心跳"]
```

---

## 2. 服务定义与方法签名

服务是一个嵌入了 `fun.Ctx` 的普通 Go 结构体，其导出方法会自动注册为 RPC 端点：

```go
type OrderSvc struct {
	fun.Ctx
	DB *store.DB // 指针结构体字段会自动注入（见第 6 节），无需额外标签
}
```

### 支持的方法签名

注册期会严格校验方法签名，不符合以下五种形态之一会在启动时直接 `panic`：

| 形态 | 方法签名示例 | 适用场景 |
|---|---|---|
| 无参无返回数据 | `func (s *Svc) Ping() error` | 心跳检测、无参触发操作 |
| DTO + 无返回数据 | `func (s *Svc) Cancel(dto CancelDto) error` | 写操作、状态变更 |
| DTO + 返回数据 | `func (s *Svc) Get(dto GetDto) (OrderDto, error)` | 标准查询、带返回值的写操作 |
| 无 DTO + 返回数据 | `func (s *Svc) List() ([]OrderDto, error)` | 无参列表查询 |
| 流式推送 | `func (s *Svc) Chat(dto ChatDto) (*fun.Stream[T], error)` | LLM 输出、实时日志、事件推送 |

### 核心规则

- **参数限制**：最多只能有 1 个参数，且必须是 **struct 值**（不能是指针），即 DTO。
- **返回值限制**：仅支持 `error`、`(T, error)`、`(*fun.Stream[T], error)` 三种。
- **可见性**：首字母小写的方法不导出、不注册。
- **注册名**：默认格式为 `服务结构体名.方法名`（如 `OrderSvc.Get`）；调用时首字母可小写（如 `orderSvc.get`）。
- **请求级隔离**：每次 RPC 请求都会新建一个服务实例并注入 `Ctx` 与依赖。**切勿在服务结构体中存放共享可变状态**，共享状态应通过依赖注入单例管理（见第 6 节）。
- **返回类型约束**：返回值 `T` 与 DTO 遵循同一套类型系统约束（见第 3 节）。

### 注册与启动

```go
f := fun.GetFun() // 获取进程默认实例；需要隔离多实例时使用 fun.New()
if err := f.BindService(&OrderSvc{}, &AuthGuard{}); err != nil {
	log.Fatal(err) // 依赖装配失败会返回 error；签名或类型违规则直接 panic
}
f.Start(8080)
```

> [!IMPORTANT]
> 所有注册与配置类 API（`BindService`、`BindGuard`、`BindRoute`、`CORS`、`SetBodyLimit`、`SetTimeouts`、`SetMaxConcurrency`）都**必须在 `Start` / `StartOn` 之前调用**。服务启动后运行期读取注册表不持锁，再次调用注册方法会直接 `panic`。

---

## 3. DTO 类型系统

DTO 是服务方法的唯一结构体参数。`fun` 会在**注册期**递归检查 DTO 与返回值的类型图，一旦发现不支持的类型立即 `panic`，把问题暴露在启动阶段，而不是留到生产运行期。

### 支持的类型

| 类别 | 具体类型 | 说明 |
|---|---|---|
| 定宽整型 | `int8` `int16` `int32` `int64` `uint8` `uint16` `uint32` `uint64` | 明确位宽，跨平台语义一致 |
| 字符串 | `string` | 推荐用于文本及高精度小数（如金额 `"199.00"`） |
| 布尔 | `bool` | — |
| 具名结构体 | 自定义 `struct` | 支持嵌套及递归引用自身 |
| 切片 | `[]T` | `T` 为上述任意支持的类型 |
| 指针 | `*T` | 表示**可空 / 可省略**字段 |
| 枚举 | 底层为 `uint8` 的具名类型 | 需实现 `Names()` 方法（见第 4 节） |

### 明确禁用的类型（注册期 panic）

- **`int` / `uint`**：位宽随平台变化，请使用 `int64` 等定宽类型。
- **`float32` / `float64`**：二进制浮点存在精度丢失风险，**小数与金额请使用 `string` 传输**。
- **`map` / `any` / `interface{}`**：缺乏静态 schema，无法生成强类型客户端。
- **匿名结构体、私有类型（首字母小写）、私有字段**：无法跨包导出或生成类型定义。
- **空结构体 `struct{}`、包含 `any` 的泛型结构体**：无有效字段或无法确定类型。

### 必传与可空语义

```go
type CreateOrderDto struct {
	Sku   string   // 非指针非切片 → 必传，缺失或传 null 会被框架拒绝
	Count int64    // 必传
	Note  *string  // 指针 → 可空、可省略
	Tags  []string // 切片 → 可省略（未传时为 nil）
}
```

- **前置校验**：框架会在进入业务方法前完成校验。所有**非指针且非切片**的字段必须存在且非 `null`，否则直接返回错误，业务方法不会执行。
- **切片元素**：切片元素为指针类型（如 `[]*ItemDto`）时允许元素为 `null`；非指针元素遇到 `null` 会被拒绝。
- **嵌套递归**：嵌套结构体递归适用相同的必传与可空规则。

### 键名匹配

请求 JSON 的字段名采用**大小写不敏感**匹配（基于 `encoding/json/v2` 的 `MatchCaseInsensitiveNames`），因此 `{"sku": "x"}` 与 `{"Sku": "x"}` 均能正确绑定到 `Sku` 字段。

---

## 4. 枚举

枚举是基于 `uint8` 的具名类型，必须实现 `Names() []string`，可选实现 `DisplayNames() []string`：

```go
type OrderStatus uint8

func (OrderStatus) Names() []string {
	return []string{"Pending", "Paid", "Shipped"}
}

func (OrderStatus) DisplayNames() []string {
	return []string{"待支付", "已支付", "已发货"}
}
```

- **长度一致性**：若同时实现了 `DisplayNames()`，其切片长度必须与 `Names()` 一致（注册期校验，不等则 `panic`）。
- **传输与范围校验**：线上传输数字下标（`0, 1, 2...`）。服务端会在原始数值上直接校验 `0 <= v < len(Names())`，越界（如 `256`）或非整数会被拒绝，不会发生 `uint8` 截断回绕。
- **客户端生成**：TypeScript 生成同名 `enum`（成员与 `Names()` 顺序一致）；Go 客户端生成同名 `uint8` 类型、常量以及 `Values()` / `DisplayNames()` 辅助方法。

---

## 5. 请求上下文 Ctx

嵌入在服务结构体中的 `fun.Ctx` 会在每次请求实例化时自动注入：

```go
type Ctx struct {
	Ip          string               // 客户端真实 IP（已解析 X-Forwarded-For）
	State       map[string]string    // 客户端随请求携带的 state 字典
	MethodName  string               // 当前调用的方法名
	ServiceName string               // 当前调用的服务名
	Data        *map[string]any      // 请求 data 的 map 形态（一般无需使用，DTO 已解码）
	RequestCtx  *fasthttp.RequestCtx // 底层 fasthttp 上下文（用于读写 Header/Cookie 等）
}
```

### 典型用法

```go
func (s *OrderSvc) Create(dto CreateOrderDto) (OrderDto, error) {
	token := s.State["token"] // 读取客户端携带的 state
	ip := s.Ip                // 读取客户端真实 IP（可用于风控日志）
	uid := s.RequestCtx.UserValue("uid") // 读取 Guard 注入的用户信息
	_ = token
	_ = ip
	_ = uid
	// ...
}
```

> [!TIP]
> **真实 IP 解析**：当请求存在 `X-Forwarded-For` 时，`Ctx.Ip` 会从右向左跳过私网与回环地址段，取第一个公网 IP，确保在多级反向代理（如 CDN → Nginx → 后端）下依然能拿到真实客户端 IP。

---

## 6. 依赖注入（Wired / Box）

`fun` 内置了一个轻量级依赖注入容器。在容器概念中，**Box 即单例**，按指针类型 `*T` 进行唯一索引。

```go
type Config struct {
	Port int64
}

// New 为可选初始化钩子：无参数，返回值可为 () 或 (error)
func (c *Config) New() error {
	// 数据库、Redis 等连接资源建议在此初始化；返回 error 则表示装配失败
	return nil
}

type OrderStore struct {
	Cfg *Config `fun:"auto"` // Box 内部字段：必须带 fun:"auto" 才会参与递归注入
}

type OrderSvc struct {
	fun.Ctx
	Store *OrderStore // 服务/Guard 字段：自动注入，无需标签
}

func main() {
	f := fun.GetFun()

	// 可显式获取或提前触发单例初始化
	cfg, err := fun.Wired[Config]()
	if err != nil {
		log.Fatal(err)
	}
	_ = cfg

	if err := f.BindService(&OrderSvc{}); err != nil {
		log.Fatal(err)
	}
	f.Start(8080)
}
```

### 装配规则

1. **单例入口 `fun.Wired[T]()`**：创建或获取 `*T` 单例，多次调用返回同一个实例。
2. **宿主差异**：
   - **服务与 Guard 结构体**：所有导出且为**结构体指针**的字段都会自动装配。容器已有该 Box 则直接注入，没有则在绑定期自动创建并递归解开其依赖，无需标签。
   - **Box 结构体内部**（被注入的依赖自身）：只有显式标注了 `` `fun:"auto"` `` 标签的字段才会参与递归装配；未标注的字段保持 `nil`，避免无意间拉起整棵无关依赖树。
3. **循环依赖处理**：支持 `A → B → A` 类型的循环依赖。容器会先创建占位实例并注册，再递归装配其字段。
4. **`New()` 钩子约束**：签名必须为 `()` 或 `() error`，否则注册期直接 `panic`。
5. **粘性错误**：若某类型的 `New()` 返回了 error，该错误会被缓存为粘性状态；后续再次 `Wired` 或 `BindService` 依赖该类型时会直接返回同一 error，不会反复触发重连。

> [!TIP]
> 推荐启动顺序：先调用 `fun.Wired[Config]()` 等初始化基础配置与平台连接单例，再调用 `f.BindService(...)` 绑定业务服务。

---

## 7. Guard 鉴权

Guard 是方法执行前的拦截器，定义如下：

```go
type Guard interface {
	Guard(ctx Ctx) error
}
```

### 执行机制

- **放行与短路**：返回 `nil` 表示放行；返回非 `nil` error 则立即**短路**，后续 Guard 与业务方法不再执行，错误通过统一 `Result` 响应返回客户端。
- **执行顺序**：**全局 Guard**（按 `BindGuard` 注册顺序）→ **服务级 Guard**（按 `BindService` 传入顺序）。

```go
type AuthGuard struct{}

func (g *AuthGuard) Guard(ctx fun.Ctx) error {
	token := ctx.State["token"]
	if token == "" {
		return fun.Error(4001, "未登录")
	}
	// 校验通过后，可通过 RequestCtx.SetUserValue 将身份信息传递给业务方法
	ctx.RequestCtx.SetUserValue("uid", parseUID(token))
	return nil
}

func main() {
	f := fun.GetFun()
	_ = f.BindGuard(&LogGuard{})                 // 全局：对所有服务生效
	_ = f.BindService(&OrderSvc{}, &AuthGuard{}) // 服务级：仅对 OrderSvc 生效
	_ = f.BindService(&PingSvc{})                // 不绑定服务级 Guard
}
```

- **Guard 也是 Box**：Guard 结构体内部同样支持指针字段的依赖注入。
- **自定义路由复用**：`BindRoute` 同样支持挂载 Guard（见第 11 节）。在自定义路由中，`Ctx.State` 会自动合并 URL 查询参数与表单参数，方便回调或直链鉴权。
- **工程实践建议**：鉴权信息（如 HttpOnly Cookie 或 Bearer Token）在 Guard 层统一校验后，通过 `ctx.RequestCtx.SetUserValue(...)` 传递给业务方法，业务层使用 `s.RequestCtx.UserValue(...)` 读取并执行对象级权限校验。

---

## 8. 统一响应 Result 与错误处理

所有非流式 RPC 响应均包裹在统一的 `Result` 信封中：

```ts
type result<T> = {
  code?: number;  // 业务错误码（uint16，仅当 status === 2 时存在）
  data?: T;       // 成功返回的数据；为 nil 时省略整个字段
  msg?: string;   // 错误描述
  status: number; // 状态分类，见下表
};
```

### 状态码定义

| `status` | 含义 | 来源与触发场景 |
|---|---|---|
| `0` | 成功 | 业务方法返回 `err == nil` |
| `1` | 调用失败 | 框架/协议/基础设施错误（如非法 JSON、方法不存在、DTO 校验失败、普通 `errors.New`、业务 panic 兜底等） |
| `2` | 业务失败 | 业务或 Guard 返回 `fun.Error(code, msg)`，其中的 `code`（`uint16`）与 `msg` 原样透传 |
| `4` | 外部失败 | 客户端侧请求失败（如网络断开、非 200 状态、调用方 `AbortSignal` 取消） |
| `5` | 外部超时 | 客户端侧明确的请求超时 |

### 业务错误标准写法

```go
func (s *OrderSvc) Cancel(dto CancelDto) error {
	if dto.Reason == nil {
		return fun.Error(4004, "必须填写取消原因") // status=2, code=4004
	}
	return nil
}
```

### 序列化与安全细节

- **普通 error**：返回 `errors.New(...)` 时，响应为 `status=1`，`msg` 为 `err.Error()`，不含 `code`。
- **内部错误脱敏**：JSON 解析细节、反射类型名等框架内部错误仅记录到服务端日志，客户端只收到固定安全提示，避免泄露实现细节。
- **Panic 兜底**：业务方法发生 panic 时，框架自动捕获并记录堆栈日志，向客户端返回错误响应，不会导致服务进程崩溃。
- **空切片与无数据**：空切片 `[]T{}` 序列化为 `[]` 而非 `null`；无返回数据或 `data` 为 `nil` 时省略 `data` 字段（纯成功响应极简为 `{"status":0}`）。

前端统一处理示例：

```ts
const r = await api.orderSvc.cancel({ id, reason: null });
if (r.status === 2 && r.code === 4004) {
	toast.warning(r.msg); // 明确的业务错误：直接展示提示
} else if (r.status !== 0) {
	toast.error("网络或服务异常，请稍后重试"); // 框架/网络错误：统一兜底提示
}
```

---

## 9. 线协议与精度细节

### 请求格式

所有 RPC 请求固定发送至 `POST /cell`，请求体为 JSON：

```json
{
  "serviceName": "orderSvc",
  "methodName": "create",
  "data": { "sku": "x", "count": 2 },
  "state": { "token": "..." }
}
```

- `serviceName`、`methodName`：必填，首字母大小写不敏感。
- `data`：可选（无 DTO 的方法可省略）；`"data": null` 等价于未提供。
- `state`：可选字符串字典，服务端通过 `Ctx.State` 读取，适合传递 token、请求 ID、会话纪元等横切元数据。

### int64 全链路精度无损

JavaScript 的 `number` 类型基于 IEEE 754 双精度浮点数，安全整数上限为 `2^53 - 1`（`9007199254740991`）。`fun` 从设计上彻底避免了大整数（如雪花 ID）精度丢失：

1. **服务端解码**：请求体中的 `data` 以**原始 JSON 字节**切片保存，直接解码为目标 DTO，不经过 `map[string]any` 的 `float64` 往返转换。
2. **服务端编码**：响应序列化采用 `jsontext` token 级流式变换将键名转为首字母小写，数字字面量**零拷贝原样透传**。
3. **TS 客户端**：内置无依赖的 lossless JSON 解析器——超出 `Number.MAX_SAFE_INTEGER` 的整数字面量自动解析为 **`BigInt`**，请求序列化时再还原为标准 JSON 数字字面量。

### 键名大小写与 JSON v2 严格校验

- **键名递归小写**：响应对象的所有键（含嵌套结构体与切片中的对象）递归转首字母小写；若转换后发生重名（如同时存在 `Name` 和 `name`），两个字段均会保留。
- **JSON v2 严格性（v1.5+）**：框架基于 Go 1.27 `encoding/json/v2`，**重复键名**与**非法 UTF-8 字节**会被直接拒绝并返回错误。

---

## 10. 流式响应（NDJSON）

方法返回 `(*fun.Stream[T], error)` 即自动成为流式端点。响应头为 `Content-Type: application/x-ndjson`，每条消息占一行 JSON：

```go
func (s *ChatSvc) Chat(dto ChatDto) (*fun.Stream[string], error) {
	st := &fun.Stream[string]{}

	// 可选：注册清理回调，必须在 return 前同步注册
	st.OnClose(func() {
		releaseResource(dto.Prompt)
	})

	go func() {
		defer st.Close() // 必须关闭，否则客户端会一直等待
		for chunk := range llmOutput {
			if err := st.Send(chunk); err != nil {
				return // 客户端已断开或流已关闭，立即退出防 goroutine 泄漏
			}
		}
	}()

	return st, nil
}
```

### 规则与可靠性语义

- **类型约束**：消息类型 `T` 受 DTO 同一套类型系统约束；若需推送动态结构，可显式声明 `*fun.Stream[any]`（TS 客户端生成 `data: any`）。
- **防泄漏**：`Send` 在连接断开或流关闭后返回非 `nil` error，**生产循环必须检查并退出**。
- **无竞态启动**：在框架注入底层推送通道前，业务协程调用 `Send` 或 `Close` 会自动阻塞等待，无启动时序竞态。
- **`OnClose` 回调**：业务主动调用 `Close()` 时同步执行；框架检测到写入失败或建流取消时异步触发，不阻塞响应收尾。
- **25 秒服务端心跳**：当业务长时间未调用 `Send` 时，服务端每 25 秒自动写入一个空行，防止移动网络 CGNAT（约 60s）或 CDN/网关（约 120s）因空闲掐断连接；NDJSON 解析器会自动忽略空行。
- **边界情况**：建流前直接返回普通 `error` 会按非流式 `Result` 返回；建流后直接 `st.Close()` 不发送任何消息是合法的空流。

---

## 11. 自定义路由

对于 `/cell` 无法覆盖的场景（如 `GET` 直链下载、健康检查、第三方支付回调、Multipart 文件上传），可使用 `BindRoute`：

```go
// 精确路由：直写响应
f.BindRoute("GET", "/healthz", func(c *fun.RouteCtx) error {
	c.RequestCtx.WriteString("ok")
	return nil // 返回 nil 表示已自行处理响应，框架不再覆盖输出
})

// 通配符路由 + 路由级 Guard
f.BindRoute("GET", "/image/*", func(c *fun.RouteCtx) error {
	key := c.Wildcard // 获取 /image/ 之后的剩余路径（不含前导 /）
	if key == "" {
		return fun.Error(4004, "not found") // 返回 error 则走统一 Result 错误响应
	}
	// ...
	return nil
}, &AuthGuard{})
```

### `RouteCtx` 结构

```go
type RouteCtx struct {
	RequestCtx *fasthttp.RequestCtx // 完整 fasthttp 请求上下文
	Data       map[string]string    // URL 查询参数 + x-www-form-urlencoded 表单参数合并
	Wildcard   string               // 通配符 /* 匹配到的剩余路径
}

// 便捷读取参数，不存在时返回空字符串
val := c.Param("token")
```

### 路由规则

- `method` 大小写不敏感；`path` 必须以 `/` 开头；`/cell` 与 `/cell/*` 为框架保留路径，不可注册。
- **匹配优先级**：精确路由优先于通配符路由；`/prefix/*` 同时匹配 `/prefix` 与 `/prefix/...` 任意子路径。
- **表单限制**：`Data` 与 `Param` 仅自动合并 `application/x-www-form-urlencoded` 表单，**不包含 `multipart/form-data`**。
- **大文件上传**：fasthttp 默认请求体上限为 4MB，上传大文件需在 `Start` 前调用 `SetBodyLimit` 放宽限制：

```go
f.SetBodyLimit(64 << 20) // 调整为 64MB（传入 <= 0 恢复默认 4MB）
f.BindRoute("POST", "/upload", func(c *fun.RouteCtx) error {
	form, err := c.RequestCtx.MultipartForm()
	if err != nil {
		return err
	}
	_ = form
	return nil
})
```

---

## 12. CORS 跨域

```go
f.CORS("https://app.example.com", "https://admin.example.com") // 须在 Start 前调用
```

- **来源白名单**：仅当请求 `Origin` 命中白名单（大小写不敏感）时，才回显该 `Origin` 并设置 `Access-Control-Allow-Credentials: true`；未命中则不附加任何 CORS 头，避免 `*` 通配带来的安全隐患。
- **全局覆盖**：对 `/cell` 以及所有自定义精确/通配路由统一生效。
- **预检直答**：携带 `Access-Control-Request-Method` 的 `OPTIONS` 预检请求由框架直接返回 `204`，按需回显 `Access-Control-Request-Headers`，预检缓存时间为 24 小时，不进入业务或 Guard。
- **零开销**：不调用 `CORS` 时不会输出任何跨域响应头。

> [!TIP]
> 开发环境通常使用 Vite/Webpack 代理转发（见第 18 节），生产环境同域部署也不需要开启 CORS；仅在前端与后端跨域直连（如独立文档站、第三方站点接入）时才需配置 `CORS`。

---

## 13. 服务器配置与生命周期

### 配置选项

```go
f := fun.GetFun()

f.SetBodyLimit(64 << 20)                          // 请求体上限，默认 4MB
f.SetTimeouts(30*time.Second, 0, 60*time.Second)  // read / write / idle
f.SetMaxConcurrency(4096)                         // 最大并发连接数，0 表示不限制
f.CORS("https://app.example.com")

// 启动监听（阻塞当前 goroutine）
f.Start(8080)             // 等价于 f.StartOn(":8080")
// f.StartOn("127.0.0.1:9000")
```

| 配置项 | 默认值 | 说明 |
|---|---|---|
| `BodyLimit` | `4MB` (`4 * 1024 * 1024`) | 传入 `<= 0` 恢复默认值 |
| `ReadTimeout` | `60s` | 读取请求超时 |
| `WriteTimeout` | `0`（无超时） | **请务必保持为 `0`** |
| `IdleTimeout` | `120s` | Keep-Alive 空闲连接超时 |
| `MaxConcurrency` | `0`（无限制） | 最大并发连接数 |

> [!WARNING]
> **`WriteTimeout` 必须保持为 `0`**：在 fasthttp 中，`WriteTimeout` 覆盖整个响应的生命周期。如果设置非零值，长耗时请求或流式响应会在到达阈值时被强制掐断。

### 优雅停机（Graceful Shutdown）

```go
go f.Start(8080)

quit := make(chan os.Signal, 1)
signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
<-quit

ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
if err := f.Shutdown(ctx); err != nil {
	log.Println("shutdown:", err)
}
```

- `Shutdown(ctx)` 会停止接收新连接，并**等待在途请求（含流式响应）完成**，直到 `ctx` 超时或全部结束。
- 若服务仍在启动中，会等待监听就绪后再执行停机；若 `ctx` 提前取消会返回其错误且可安全重试；未启动时为空操作。
- 对同一实例重复调用 `Start` / `StartOn` 会直接 `panic`。
- 单元测试或单进程多服务隔离场景可使用 `fun.New()` 创建独立实例。

---

## 14. 日志

```go
fun.ConfigLogger(fun.Logger{
	Mode:           fun.FileMode,  // TerminalMode（默认）或 FileMode
	Level:          fun.InfoLevel, // Panic < Error < Warn < Info < Debug < Trace（默认 TraceLevel）
	LogFilePath:    "./log",       // FileMode 必填，默认 "../log"
	MaxSizeFile:    64,            // 单文件上限（MB），0 表示不限制
	MaxNumberFiles: 30,            // 最多保留文件数，0 表示不限制
	ExpireLogsDays: 30,            // 日志保留天数，0 表示不限制
})
```

### 日志级别与输出 API

- **级别顺序**：`PanicLevel` < `ErrorLevel` < `WarnLevel` < `InfoLevel` < `DebugLevel` < `TraceLevel`。配置级别及更严重的日志均会输出（例如 `InfoLevel` 会输出 Panic/Error/Warn/Info）。
- **打印函数**：`fun.TraceLogger`、`fun.DebugLogger`、`fun.InfoLogger`、`fun.WarnLogger`、`fun.ErrorLogger`、`fun.PanicLogger`（变参拼接，自动附带时间戳、级别与调用位置）。

### 两种文件写入模式对比

| 模式配置函数 | 写入机制 | 适用场景 |
|---|---|---|
| `fun.ConfigLogger(...)` | 每条日志独立打开并关闭文件 | 兼容外部轮转工具（如 `logrotate`）或多方共享日志目录 |
| `fun.ConfigLoggerWithFileReuse(...)` | 复用当前文件句柄，仅在跨天、达到 `MaxSizeFile` 或重新配置时切换文件 | **高吞吐高性能场景**（要求当前进程独占日志目录，无外部轮转） |

- 内部异步缓冲队列满时，两种模式均会降级为同步写出，**确保不丢日志**。
- 运行期重新调用 `ConfigLogger` 线程安全（受读写锁保护）。

---

## 15. TypeScript 客户端

### 生成客户端代码

```go
// cmd/gen/main.go
package main

import (
	"github.com/chiyilab/fun"
	"myapp/service"
)

func main() {
	f := fun.New()
	f.BindServiceForGen(&service.OrderSvc{}) // 关键：使用 ForGen 仅收集元信息
	f.BindServiceForGen(&service.ChatSvc{})

	fun.SetOutput("./frontend/src/api")
	fun.GenCode(fun.GenTs{}) // 产物落在 ./frontend/src/api/ts/
}
```

生成的目录结构：

```text
ts/
├── client.ts          # Client 基类、result<T> 类型、拦截器、lossless JSON 编解码
├── fun.ts             # api.create(url) 聚合入口
├── orderSvc.ts        # 按服务拆分的强类型方法封装
├── createOrderDto.ts  # DTO / View 类型定义
└── orderStatus.ts     # 枚举定义
```

> [!TIP]
> **为什么使用 `BindServiceForGen`？**
> 它只通过反射收集服务与类型元数据，**不会触发依赖注入与数据库连接**，非常适合在 CI 或本地无库环境下运行。生成结果按名称严格排序，保证每次输出字节级确定性。实际开发更推荐直接使用 `fun gen ts`（见第 17 节），无需手写生成入口。

### 基础调用

```ts
import api from "./api/ts/fun";

const c = api.create("/api"); // 配合 Vite 代理使用前缀；直连则传完整 origin

// 普通 RPC 调用
const r = await c.orderSvc.create({ sku: "x", count: 2 });
if (r.status === 0) {
	console.log(r.data.id); // 超 2^53 的雪花 ID 自动为 BigInt，精度无损
}

// 流式调用
await c.chatSvc.chat({ prompt: "hi" }, (msg) => {
	console.log(msg);
});
```

### 每调用选项（`signal` 与 `state`）

```ts
const ctrl = new AbortController();

// 传入 AbortSignal 取消请求，或传入本次请求的 state 字典
const r = await c.orderSvc.create(
	{ sku: "x", count: 2 },
	{
		signal: ctrl.signal,
		state: { token: getToken(), epoch: getEpoch() },
	},
);
```

框架自身不硬编码请求超时，超时控制完全交由调用方（`AbortSignal.timeout(...)`）或网关层决定，框架只负责将所有失败归一为标准的 `Result`。

### 流式重连与空闲看门狗

```ts
await c.chatSvc.watch(
	() => ({ cursor: lastCursor() }), // dto 支持工厂函数：每次重连自动重新求值以刷新游标
	(msg) => {
		lastCursor = msg.cursor;
		render(msg);
	},
	{
		// 开启断线重连（默认关闭）：采用指数退避 + 0.75~1.25 随机抖动
		retry: { maxAttempts: Infinity, baseDelayMs: 500, maxDelayMs: 10000 },
		// 空闲看门狗：超过 45s 未收到任何字节（含服务端心跳）即判定断连并触发重连
		idleTimeoutMs: 45000,
	},
);
```

### 拦截器

```ts
// 请求拦截器：可动态修改 state（如统一注入鉴权 token）
c.addRequestInterceptor((svc, method, state, dto) => {
	state.token = getToken();
});

// 响应拦截器（推荐四参形态，可获取完整上下文）
c.addResponseInterceptor((svc, method, result, context) => {
	// context.requestState: 本次请求 state 的只读快照
	// context.response?: 原生 Fetch Response 对象（可读 Header 与 HTTP 状态码）
	if (result.status === 2 && result.code === 4001) {
		logout();
	}
});
```

> [!NOTE]
> **所有失败路径**（网络断开、HTTP 非 200、网关返回 HTML 错误页、非法 JSON、请求取消、拦截器异常）都会被统一归一为 `Result` 并经过响应拦截器，不存在绕过拦截器的未捕获通道。

### 大整数处理注意事项

超出 `Number.MAX_SAFE_INTEGER` 的整数字面量会自动解析为 `BigInt`。请注意在 JavaScript 中 `BigInt` 与 `number` 直接混算会抛出 `TypeError`；展示时使用 `String(id)`，比较时确保两侧类型一致。如需替换为其他库，修改 `client.ts` 顶部的编解码辅助函数即可。

---

## 16. Go 客户端

微服务之间互调可生成强类型 Go 客户端（生成的包名为 `api`，同样基于 `encoding/json/v2`，消费方需使用 **Go 1.27+** 构建）：

```go
f := fun.New()
f.BindServiceForGen(&service.OrderSvc{})
f.BindServiceForGen(&service.ChatSvc{})

fun.SetOutput("./api")
fun.GenCode(fun.GenGo{}) // 产物落在 ./api/go/
```

生成的目录结构：

```text
go/
├── fun.go               # Client、Result[T]、Request/Stream 泛型函数、CreateApi
├── order_svc.go         # 服务客户端封装
├── create_order_dto.go  # DTO 结构体（带 camelCase json tag）
└── order_status.go      # 枚举常量与辅助方法
```

### 调用与配置

```go
import "example.com/myapp/api/go" // package api

c, err := api.CreateApi("http://order-svc:8080")
if err != nil {
	log.Fatal(err)
}

// 全局配置与拦截器
c.SetState(map[string]string{"token": t})
c.SetHttpClient(&http.Client{Timeout: 10 * time.Second})
c.AddRequestInterceptor(func(svc, method string, dto any) error { return nil })
c.AddResponseInterceptor(func(svc, method string, r api.Result[any]) error { return nil })

// 1. 普通调用（error-only 方法返回 Result[Void]）
r := c.OrderSvc.Create(api.CreateOrderDto{Sku: "x", Count: 2})
if r.Status == 0 {
	fmt.Println(*r.Data)
}

// 2. 基础流式调用
ch, err := c.ChatSvc.Chat(api.ChatDto{Prompt: "hi"})
if err != nil {
	log.Fatal(err)
}
for msg := range ch {
	fmt.Println(msg)
}

// 3. 可取消流式调用（提前退出务必调用 cancel 释放底层连接）
ctx, cancel := context.WithCancel(context.Background())
defer cancel()

messages, terminal, err := api.StreamWithContext[string](ctx, c.Client, "ChatSvc", "Chat", api.ChatDto{Prompt: "x"})
if err != nil {
	log.Fatal(err)
}
for msg := range messages {
	if shouldStop(msg) {
		cancel()
		break
	}
}
if err := <-terminal; err != nil {
	// 正常 EOF 为 nil；否则为取消、读错误或非法 NDJSON 行
	log.Println("stream ended with error:", err)
}
```

---

## 17. fun-cli 工具链

配套 CLI 工具独立维护于 [github.com/chiyilab/fun-cli](https://github.com/chiyilab/fun-cli)（纯 Go 标准库实现，零外部依赖）：

```bash
go install github.com/chiyilab/fun-cli/cmd/fun@latest
```

| 命令 | 说明 |
|---|---|
| `fun new <名称\|模块路径>` | 创建新项目模板（`go.mod` + 示例服务 + README）；支持 `-local ../fun` 本地开发联调 |
| `fun gen [ts\|go]` | AST 扫描项目中的 `BindService`/`BindServiceForGen`，自动采集元数据并生成客户端，无需启动数据库；支持 `-o` 指定输出目录，`-from meta.json` 直接消费元数据 |
| `fun run` | 开发热更新：监听 `.go` / `go.mod` / `go.sum` 变更并自动重编译重启；编译失败时保留旧进程继续服务 |
| `fun docs` | 启动本地在线 API 文档站：支持服务/方法树、DTO 表单、枚举下拉、State 注入、真实请求调测与 NDJSON 流式逐行预览；源码变更自动刷新。常用参数：`-addr`（默认 `127.0.0.1:7788`）、`-upstream`、`-no-run`、`-edits`（文档备注保存路径，默认 `fun-docs-edits.json`） |

- `fun gen` / `fun run` / `fun docs` 与框架内置 `GenCode` 共享完全一致的模板与生成逻辑。
- 支持多 `main` 入口项目：扫描到的服务元数据会自动合并并去重。

---

## 18. 部署建议

### 开发期：Vite 代理

将前端 `/api` 前缀代理到后端，避免跨域配置：

```ts
// vite.config.ts
export default defineConfig({
	server: {
		proxy: {
			"/api": {
				target: "http://127.0.0.1:8080",
				rewrite: (p) => p.replace(/^\/api/, ""), // /api/cell → /cell
			},
		},
	},
});
```

### 生产期：Nginx 同源反代

```nginx
location /api/ {
    proxy_pass http://127.0.0.1:8080/;  # 尾斜杠自动剥离 /api 前缀
    proxy_http_version 1.1;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;

    # 流式响应必需配置：关闭代理缓冲并延长读超时
    proxy_buffering off;
    proxy_read_timeout 3600s;
}
```

**部署要点：**

- **流式必须关闭缓冲**：未设置 `proxy_buffering off` 时，Nginx 会攒批缓冲响应体，导致前端无法实时收到 NDJSON 消息。
- **超时统一收口**：`fun` 服务端不设应用层写超时，建议在 Nginx/网关层按业务场景统一控制超时策略。
- **真实 IP 透传**：正确配置 `X-Forwarded-For` 后，服务端 `Ctx.Ip` 会自动过滤内网代理节点并提取真实客户端 IP。

---

## 19. FAQ / 常见问题

<details>
<summary><strong>Q: 为什么 DTO 里使用 int / float64 / map 启动就会 panic？</strong></summary>

这是类型系统的有意设计：`int` 位宽跨平台不定、`float` 存在二进制精度丢失、`map` 缺乏静态 schema 无法生成强类型客户端。请改用 `int64`、`string`（传输小数/金额）和具名 `struct`。
</details>

<details>
<summary><strong>Q: 请求报错 "must be a pointer or have a corresponding field"？</strong></summary>

非指针且非切片的字段在 DTO 中属于**必传字段**，客户端漏传或传入了 `null`。请检查客户端传参，或将 Go 结构体中的该字段改为指针 `*T` 表示可空。
</details>

<details>
<summary><strong>Q: 调用时提示 method not found？</strong></summary>

请依次排查：1) Go 方法名首字母是否大写（未导出方法不会注册）；2) 服务是否已调用 `BindService`；3) 请求中的 `serviceName` / `methodName` 拼写是否正确。
</details>

<details>
<summary><strong>Q: 流式响应客户端一直挂起不结束？</strong></summary>

服务端生产协程在结束推送后忘记调用 `st.Close()`。同时请确保循环中检查 `st.Send(...)` 的返回值，遇到 error 立即退出协程，防止 goroutine 泄漏。
</details>

<details>
<summary><strong>Q: 流式响应在 Nginx 后失去实时性或中途断连？</strong></summary>

确认 Nginx 已配置 `proxy_buffering off` 与足够长的 `proxy_read_timeout`。服务端已内置 25s 心跳，若经过复杂中间盒网关，可在 TS 客户端开启 `idleTimeoutMs` 看门狗与 `retry` 自动重连。
</details>

<details>
<summary><strong>Q: 生成客户端时报错连接不上数据库或 Redis？</strong></summary>

生成入口误用了 `BindService`（会触发依赖注入与 `New()` 初始化）。请改用 `BindServiceForGen`，或直接使用 `fun gen` 命令。
</details>

<details>
<summary><strong>Q: 前端收到的雪花 ID 最后几位不对？</strong></summary>

请确认使用的是当前版本生成的 `client.ts`（内置 lossless 解析，超 `2^53` 自动转为 `BigInt`），且前端代码中没有用 `Number(...)` 或算术运算符将其隐式转回普通数字。
</details>

<details>
<summary><strong>Q: 请求 JSON 包含重复键或非法 UTF-8 时报错？</strong></summary>

这是 `v1.5+` 迁移到 `encoding/json/v2` 后的严格校验行为，请修复客户端序列化逻辑。
</details>

<details>
<summary><strong>Q: 可以在服务结构体中保存共享状态吗？</strong></summary>

不可以。`fun` 为每次请求创建独立的服务实例。共享状态（如配置、连接池、内存缓存）应封装为 Box，通过 `fun.Wired[T]()` 单例注入。
</details>

<details>
<summary><strong>Q: Guard 中如何把鉴权后的用户信息传递给业务方法？</strong></summary>

在 Guard 中调用 `ctx.RequestCtx.SetUserValue("uid", uid)` 写入，在业务方法中通过 `s.RequestCtx.UserValue("uid")` 读取。
</details>

<details>
<summary><strong>Q: 可以把 fun 挂载到 net/http 或 Gin 中运行吗？</strong></summary>

不支持。`fun` 深度绑定 `fasthttp` 以追求极致性能。若需与现有系统共存，可通过 `BindRoute` 承接扩展路由，或在 Nginx 层按路径前缀分流。
</details>

---

## 20. 版本沿革

| 版本 | 核心变更 |
|---|---|
| **v1.6.1** | Module 路径正式迁移至 `github.com/chiyilab/fun` |
| **v1.6.0** | RPC 派发、DTO 校验、JSON 编码、通配路由与代码生成性能优化；新增 `StreamWithContext` 与 `ConfigLoggerWithFileReuse`；修复启停、流式清理与指针切片生成问题 |
| **v1.5.0** | 升级 **Go 1.27 + `encoding/json/v2`**：DTO 原始字节解码、token 级键名小写化；严格拒绝重复键与非法 UTF-8 |
| **v1.4.4** | Module 迁移至 `github.com/chiyiyilab/fun` |
| **v1.4.3** | `Ctx.Ip` 解析 `X-Forwarded-For` 从右向左跳过私网段 |
| **v1.4.0 – v1.4.2** | `Stream[T]` 泛型化；修复流式方法 DTO 参数生成问题 |
| **v1.3.6 – v1.3.7** | 流式可靠性增强（服务端 25s 心跳、TS 客户端原生重连与空闲看门狗）；支持 `return` 前同步注册 `OnClose` |
| **v1.3.5** | 新增 `CORS` 来源白名单，统一覆盖 `/cell` 与自定义路由 |
| **v1.3.3 – v1.3.4** | 新增 `SetBodyLimit` 支持大文件上传；服务端安全加固与错误通道 API |
| **v1.3.1 – v1.3.2** | TS 客户端所有失败路径归一为 `Result` 并必经响应拦截器；支持 per-request `state` 与 `BindServiceForGen` |
| **v1.1.0 – v1.3.0** | 新增 `BindRoute` 自定义路由与 `/prefix/*` 通配符路由 |

---

## 社区交流

- **客服 QQ**：`1114639355`
- **QQ 交流群**：`605067997`
- **邮箱**：`1114639355@qq.com`
