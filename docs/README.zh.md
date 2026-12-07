# fun 使用手册

> 适用版本：**v1.6.1+**，要求 **Go 1.27** 或更高版本。
> Module 路径 `github.com/chiyilab/fun`。
> 历史路径 `github.com/chiyiyilab/fun`（v1.4.4–v1.6.0）与 `github.com/cyi-cc/fun`（≤v1.4.3）
> 经 GitHub 重定向仍可拉取，新项请直接用新路径。

fun 是基于 fasthttp 的单端点 RPC 框架：全部业务调用走 `POST /cell` 一个端点，
按 `serviceName.methodName` 反射分发。你在 Go 里声明服务与方法签名一次，
框架负责参数校验、依赖注入、鉴权、流式推送，并生成 TypeScript / Go 双端强类型客户端。

---

## 目录

1. [安装与快速开始](#1-安装与快速开始)
2. [服务定义与方法签名](#2-服务定义与方法签名)
3. [DTO 类型系统](#3-dto-类型系统)
4. [枚举](#4-枚举)
5. [请求上下文 Ctx](#5-请求上下文-ctx)
6. [依赖注入（Wired / Box）](#6-依赖注入wired--box)
7. [Guard 鉴权](#7-guard-鉴权)
8. [统一响应 Result 与错误处理](#8-统一响应-result-与错误处理)
9. [线协议细节](#9-线协议细节)
10. [流式响应（NDJSON）](#10-流式响应ndjson)
11. [自定义路由](#11-自定义路由)
12. [CORS 跨域](#12-cors-跨域)
13. [服务器配置与生命周期](#13-服务器配置与生命周期)
14. [日志](#14-日志)
15. [TypeScript 客户端](#15-typescript-客户端)
16. [Go 客户端](#16-go-客户端)
17. [fun-cli 工具链](#17-fun-cli-工具链)
18. [部署建议](#18-部署建议)
19. [FAQ / 常见坑](#19-faq--常见坑)
20. [版本沿革](#20-版本沿革)

---

## 1. 安装与快速开始

要求 Go 1.27+：

```bash
go get github.com/chiyilab/fun@latest
```

最小可运行服务：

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

```bash
curl -X POST localhost:8080/cell \
  -H 'Content-Type: application/json' \
  -d '{"serviceName":"greetSvc","methodName":"hello","data":{"name":"world"}}'
# {"data":"hello world","status":0}
```

要点速览：

- `serviceName` / `methodName` 首字母大小写不敏感（服务端统一按首字母大写匹配导出方法）。
- 响应键递归转首字母小写，前端按 camelCase 取值。
- 非 `/cell` 路径返回 404；`/cell` 只接受 POST，其余方法 405。

也可以直接用脚手架起完整项目（含生成/热更新/文档站约定）：

```bash
go install github.com/chiyilab/fun-cli/cmd/fun@latest
fun new myapp
```

---

## 2. 服务定义与方法签名

服务是普通结构体，**嵌入 `fun.Ctx`**，导出方法即 RPC 端点：

```go
type OrderSvc struct {
    fun.Ctx
    DB *store.DB // 指针结构体字段自动注入（见第 6 节）；无需标签
}
```

**方法签名约束（注册期校验，违反即 panic）：**

| 形态 | 签名 | 用途 |
|---|---|---|
| 无参数无返回数据 | `func (s *Svc) Ping() error` | 心跳、触发类 |
| DTO + 无返回数据 | `func (s *Svc) Cancel(dto CancelDto) error` | 写操作 |
| DTO + 返回数据 | `func (s *Svc) Get(dto GetDto) (OrderDto, error)` | 标准查询 |
| 无 DTO + 返回数据 | `func (s *Svc) List() ([]OrderDto, error)` | 无参查询 |
| 流式 | `func (s *Svc) Chat(dto ChatDto) (*fun.Stream[T], error)` | 流式推送 |

规则细节：

- 参数**最多一个**，且必须是 struct 值（非指针）——即 DTO。
- 返回值只支持 `error` / `(T, error)` / `(*Stream[T], error)` 三种。
- 首字母小写的方法**不导出、不注册**。
- 注册名：`服务结构体名.方法名`（`OrderSvc.Get`）；线上调用时首字母可小写。
- **每请求新建服务实例**并注入 `Ctx` 与依赖——不要在服务结构体里放共享状态；
  共享状态走依赖注入的单例（第 6 节）。
- 返回数据 `T` 与 DTO 受同一套类型系统约束（下一节）。

注册与启动：

```go
f := fun.GetFun()        // 默认实例；需要多实例时用 fun.New()
err := f.BindService(&OrderSvc{}, &AuthGuard{}) // 服务级 Guard 可选，见第 7 节
if err != nil {
    log.Fatal(err) // 依赖装配失败以 error 返回；签名违法直接 panic
}
f.Start(8080)
```

所有注册类 API（`BindService` / `BindGuard` / `BindRoute` / `CORS` / `Set*`）
必须在 `Start` 之前调用，之后调用直接 panic（运行期注册表读取不持锁）。

---

## 3. DTO 类型系统

DTO 就是方法的唯一 struct 参数。类型系统在**注册期**递归校验，不支持的类型直接 panic——
问题暴露在启动时，而不是生产运行期。

**支持的类型：**

| 类别 | 类型 |
|---|---|
| 定宽整型 | `int8` `int16` `int32` `int64` `uint8` `uint16` `uint32` `uint64` |
| 字符串 | `string` |
| 布尔 | `bool` |
| 具名结构体 | 自定义 struct（可嵌套、可递归引用自身） |
| 切片 | `[]T`，T 为以上任意类型 |
| 指针 | `*T`——表示**可空/可省略**字段 |
| 枚举 | uint8 底线的具名类型 + `Names()` 方法（见第 4 节） |

**明确不支持（注册期 panic）：**

- `int` / `uint`（位宽不定，跨平台不可移植）——用 `int64` 等定宽类型
- `float32` / `float64`（精度不可控）——**小数用 string 传输**（如金额 `"199.00"`）
- `map` / `any` / `interface{}`（无 schema，无法生成强类型客户端）
- 匿名结构体、私有（首字母小写）类型、私有字段
- 空结构体、含 any 的泛型类型

**必传与可空：**

```go
type CreateOrderDto struct {
    Sku    string   // 非指针非切片 → 必传，漏传或 null 请求被拒绝
    Count  int64    // 必传
    Note   *string  // 指针 → 可空、可省略
    Tags   []string // 切片 → 可省略（省略时为 nil）
}
```

- 校验在方法调用前完成：**非指针且非切片字段必须出现且非 null**，否则请求被拦截返回错误，
  业务方法不会执行。
- 切片元素为指针类型时，元素可 null；非指针元素遇 null 拒绝。
- 嵌套 struct 递归适用同一规则。

**键名匹配：** 请求 JSON 键按大小写不敏感匹配 Go 字段（v1.5+ json/v2 加了
`MatchCaseInsensitiveNames` 显式保持 v1 线协议习惯）——`{"sku": ...}` 与 `{"Sku": ...}` 都能命中 `Sku`。

---

## 4. 枚举

枚举是 uint8 底线的具名类型，实现 `Names()`，可选 `DisplayNames()`：

```go
type OrderStatus uint8

func (OrderStatus) Names() []string        { return []string{"Pending", "Paid", "Shipped"} }
func (OrderStatus) DisplayNames() []string { return []string{"待支付", "已支付", "已发货"} }
```

- `Names` 与 `DisplayNames` 长度必须一致（注册期校验）。
- 线上传输数字下标；服务端在原始数值上校验范围（0 ≤ v < len(Names)），
  越界或非整数拒绝——256 之类会先比范围再截断，不会静默绕回 0。
- TS 客户端生成同名 `enum`（`Pending`/`Paid`/`Shipped` 成员与顺序一致）。

---

## 5. 请求上下文 Ctx

服务结构体嵌入的 `fun.Ctx` 在每请求实例化时注入：

```go
type Ctx struct {
    Ip          string                 // 客户端 IP（已解析 X-Forwarded-For）
    State       map[string]string      // 客户端随请求携带的 state 字典
    MethodName  string                 // 当前方法名
    ServiceName string                 // 当前服务名
    Data        *map[string]any        // 请求 data 的 map 形态（一般用不到，DTO 已解码好）
    RequestCtx  *fasthttp.RequestCtx   // 底层 fasthttp 上下文（高级用法逃生舱）
}
```

典型用法：

```go
func (s *OrderSvc) Create(dto CreateOrderDto) (OrderDto, error) {
    userId := s.State["uid"]  // Guard 校验后写入的会话信息也可经 State 传递
    ip := s.Ip                // 风控日志
    _ = s.RequestCtx          // 需要读写原始 header 时用
    ...
}
```

**IP 解析（v1.4.3+）：** 存在 `X-Forwarded-For` 时从右向左跳过私网/回环段，
取第一个公网地址——多级代理下拿到真实客户端 IP 而不是内网网关。

---

## 6. 依赖注入（Wired / Box）

fun 内置一个极简容器。**Box = 单例**，按指针类型 `*T` 索引：

```go
type Config struct {
    Port int64
}

func (c *Config) New() error {
    // 可选初始化钩子：无参，返回 () 或 (error)
    // 连接类资源（DB/Redis）在这里建连；返回 error 即装配失败
    return nil
}

type OrderSvc struct {
    fun.Ctx
    Cfg *Config // 服务字段：自动注入，未装配过则在绑定期创建
}

type OrderStore struct {
    Cfg *Config `fun:"auto"` // Box 内部：需要 auto 标签才参与递归装配
}

func main() {
    f := fun.GetFun()
    cfg, err := fun.Wired[Config]() // 显式创建/获取单例
    if err != nil { log.Fatal(err) }
    _ = cfg
    f.BindService(&OrderSvc{})
    f.Start(8080)
}
```

规则：

- `Wired[T]()` 泛型入口：`*T` 的单例，重复调用返回同一实例。
- 字段注入规则按宿主类型分两种：
  - **服务与 Guard 结构体**：导出字段只要是指向结构体的指针就会被自动装配——容器已有该 Box
    直接注入，没有则在绑定期自动创建（递归解开其自身依赖），无需任何标签；
  - **Box 结构体内部**（被注入的依赖自身）：只有带 **`fun:"auto"` 标签**的字段参与递归装配
    （A 依赖 B 依赖 C 自动链式创建），无标签字段保持 nil——防止无意触发整棵依赖树。
- **循环依赖**（A→B→A）：先入容器占位再装配，靠占位引用解开。
- `New()` 签名必须是 `()` 或 `() error`，其他签名注册期 panic。
- 装配失败是**粘性错误**：同类型再次 `Wired` 返回同一 error，不会反复重连；
  `BindService` 时若依赖的 Box 带粘性错误，BindService 返回 error。
- 推荐启动顺序：先 `Wired` 基础配置/平台单例，再 `BindService`。

---

## 7. Guard 鉴权

Guard 是方法调用前的拦截器。接口：

```go
type Guard interface {
    Guard(ctx Ctx) error
}
```

- 返回 `nil` 放行；返回 error **短路**——后续 Guard 与业务方法不再执行，
  error 走统一 Result 错误响应（`fun.Error(code, msg)` 可携带业务错误码）。
- **执行顺序：全局 Guard（`BindGuard` 注册序）→ 服务级 Guard（`BindService` 注册序）**，
  首个非 nil error 短路。

```go
type AuthGuard struct{}

func (g *AuthGuard) Guard(ctx fun.Ctx) error {
    token := ctx.State["token"]
    if token == "" {
        return fun.Error(4001, "未登录")
    }
    // 校验通过；需要把解析结果传给业务层时：
    // ctx.RequestCtx.SetUserValue("uid", uid) —— 业务方法里 s.RequestCtx.UserValue("uid") 取回
    return nil
}

func main() {
    f := fun.GetFun()
    f.BindGuard(&LogGuard{})                        // 全局：所有服务生效
    f.BindService(&OrderSvc{}, &AuthGuard{})        // 服务级：仅 OrderSvc
    f.BindService(&PingSvc{})                       // 不绑服务级 Guard
}
```

- Guard 本身也是 Box：结构体字段同样享受依赖注入。
- 自定义路由也能绑 Guard（见第 11 节），Guard 收到的 `Ctx.State` 已合并 URL 查询与表单参数——
  token 放查询参数即可鉴权回调类端点。
- 推荐姿势（vividai 实践）：**显式端点策略表**（缺省拒绝）+ Guard 从 HttpOnly Cookie 读会话，
  对象级授权在服务层用 `SetUserValue` 传递的校验结果完成。

---

## 8. 统一响应 Result 与错误处理

所有 RPC 响应统一为 Result 信封：

```ts
type result<T> = {
  code?: number;   // 业务错误码（仅 status=2）
  data?: T;        // 成功数据；为 nil 时整个字段省略
  msg?: string;    // 错误描述
  status: number;  // 状态分类，见下表
}
```

| status | 含义 | 来源 |
|---|---|---|
| 0 | 成功 | — |
| 1 | 调用失败 | 框架/协议/基础设施错误（非法 JSON、方法不存在、DTO 校验失败、业务 panic 兜底等） |
| 2 | 业务失败 | 业务返回 `fun.Error(code, msg)`，code/msg 原样透传 |
| 4 | 外部失败 | 客户端侧请求失败或调用方取消（abort） |
| 5 | 外部超时 | 客户端侧明确的超时 |

业务错误的标准写法：

```go
func (s *OrderSvc) Cancel(dto CancelDto) error {
    if dto.Reason == nil {
        return fun.Error(4004, "必须填写取消原因") // status=2, code=4004
    }
    return nil
}
```

其他细节：

- 返回普通 `errors.New(...)`：`status=1`，`msg` 为 err.Error()，无 code。
- **内部错误脱敏**：框架内部错误（JSON 解析细节、反射类型名）只记服务端日志，
  客户端收到固定提示，不外泄实现细节。
- 业务 panic 由框架兜底转错误响应，不会拖垮进程；panic 堆栈记日志。
- 成功时空 slice 序列化为 `[]` 而不是 null；data 为 nil 时整个 `data` 字段省略。
- 纯成功且无数据时响应是极致压缩的 `{"status":0}`。

前端统一处理示例：

```ts
const r = await api.orderSvc.cancel({ id, reason: null });
if (r.status === 2 && r.code === 4004) toast(r.msg);   // 业务错误：展示
else if (r.status !== 0) toast("网络或服务异常");        // 其他：笼统提示
```

---

## 9. 线协议细节

请求固定 `POST /cell`，body：

```json
{
  "serviceName": "orderSvc",
  "methodName": "create",
  "data": { "sku": "x", "count": 2 },
  "state": { "token": "..." }
}
```

- `serviceName` / `methodName` 必填，首字母大小写不敏感；缺任一返回错误。
- `data` 可选（无 DTO 方法省略）；`"data": null` 视为未提供。
- `state` 可选，字符串字典，服务端经 `Ctx.State` 读取——鉴权 token、
  请求标识、会话纪元这类"每次调用都要带但不是业务参数"的东西放这里。

**int64 精度链路（fun 的核心正确性设计）：**

1. 服务端：请求 `data` 以**原始 JSON 字节**保存，DTO 解码不经过 `map[string]any`
   的 float64 往返——`9007199254740993` 不会变成 `...992`。
2. 响应编码：`jsontext` token 级流式变换完成键名小写化，数字字面量**零拷贝原样透传**。
3. TS 客户端：自实现 lossless 解析——超出 `Number.MAX_SAFE_INTEGER` 的整数字面量
   解析为 **BigInt**，序列化时还原为数字字面量，无第三方依赖。

**键名大小写：** 响应对象的所有键**递归**转首字母小写（嵌套对象与数组内对象同样处理）。
转换后撞名（`Name` 与 `name` 并存）时两个字段都保留。

**v1.5+ JSON v2 严格性：** 框架已迁移 `encoding/json/v2`，继承了更严格的输入校验——
请求 JSON 中**重复键名**与**非法 UTF-8** 会直接报错（v1 时代静默容忍）。正常客户端无感知。

---

## 10. 流式响应（NDJSON）

方法返回 `*fun.Stream[T]` 即成流式端点，响应 `Content-Type: application/x-ndjson`，每行一个 JSON 消息：

```go
func (s *ChatSvc) Chat(dto ChatDto) (*fun.Stream[string], error) {
    st := &fun.Stream[string]{}
    st.OnClose(func() { release(dto.Prompt) }) // 可选：清理回调，须在 return 前同步注册
    go func() {
        for chunk := range llmOutput {
            if err := st.Send(chunk); err != nil {
                return // 连接已断开，停止生产
            }
        }
        st.Close() // 必须关闭，否则客户端永远等待
    }()
    return st, nil
}
```

规则与语义：

- 消息类型 `T` 由类型实参声明，受 DTO 同一套类型约束；`Stream[any]` 是显式的任意消息流
  （客户端生成 `data: any`）。
- `Send` 在连接断开或流关闭后返回 error——**生产循环必须检查**，否则 goroutine 泄漏。
- 未注入推送通道前 `Send`/`Close` 自动阻塞等待注入，业务 goroutine 与框架注入之间无竞态。
- `OnClose` 清理回调：业务主动 `Close` 时在关闭通道后同步执行；框架检测到写入失败
  或取消建流时异步执行，不阻塞响应结束。
- **服务端 25s 空闲心跳**（v1.3.6+）：业务长时间不 Send 时周期写入空行，
  防止移动 CGNAT（约 60s）/ CDN（约 120s）等中间盒静默断连；NDJSON 解析器天然忽略空行。
- 客户端断连可能要等到下一次写入或心跳才被服务端感知——长生命周期流务必用 `OnClose` 兜底资源。
- 合法零消息流（直接 `Close`）正常结束，不报错。
- 建流前返回普通 error 则按非流式 Result 应答，客户端按普通错误处理。

---

## 11. 自定义路由

`/cell` 承载不了的场景——GET 直链、健康检查、支付回调、文件上传——用 `BindRoute`：

```go
f.BindRoute("GET", "/healthz", func(c *fun.RouteCtx) error {
    c.RequestCtx.WriteString("ok")
    return nil // 返回 nil：框架不再写响应（你已直写）
})

f.BindRoute("GET", "/image/*", func(c *fun.RouteCtx) error {
    key := c.Wildcard // /image/ 之后的剩余路径（不含前导 /）
    // ...
    return fun.Error(4004, "not found") // 或返回 error：走统一 Result 错误响应
}, &AuthGuard{}) // 路由级 Guard：State 已合并查询/表单参数
```

`RouteCtx`：

```go
type RouteCtx struct {
    RequestCtx *fasthttp.RequestCtx // 完整 fasthttp 能力
    Data       map[string]string    // 查询参数 + 表单参数合并
    Wildcard   string               // 通配符匹配的剩余路径
}
c.Param(name) // 便捷取参，不存在返回空串
```

规则：

- method 大小写不敏感；path 必须以 `/` 开头；`/cell` 与 `/cell/*` 保留不可注册。
- 精确路由**优先**于通配符；`/prefix/*` 匹配 `/prefix` 及任意子路径。
- `Param` 只解析 `application/x-www-form-urlencoded` 表单；**multipart 不合并**。
- Guard 语义与 RPC 一致：返回 error 短路，走统一错误响应。

**大体积上传（v1.3.3+）：** 默认请求体上限为 fasthttp 的 4MB。multipart 大文件上传
先用 `SetBodyLimit` 放宽，处理器内经 `RequestCtx` 直接读：

```go
f.SetBodyLimit(64 << 20) // 64MB；0 或负数恢复默认 4MB。须在 Start 前
f.BindRoute("POST", "/upload", func(c *fun.RouteCtx) error {
    form, err := c.RequestCtx.MultipartForm()
    // ...
    return nil
})
```

---

## 12. CORS 跨域

```go
f.CORS("https://app.example.com", "https://admin.example.com") // Start 前调用
```

- **按需放行**：请求 `Origin` 命中白名单（大小写不敏感）才回显该来源并允许携带凭据
  （`Access-Control-Allow-Credentials: true`）；未命中不附加任何 CORS 头，浏览器自然拦截——
  不存在 `*` 裸奔。
- **覆盖全部端点**：`/cell`、自定义精确路由与通配路由统一生效。
- 预检（OPTIONS + `Access-Control-Request-Method`）由框架直接 204 应答，不进入业务；
  请求头按 `Access-Control-Request-Headers` 回显；预检结果缓存 24h。
- 不调用 `CORS` 则不加任何跨域头——纯内网/同域部署零开销。

开发期更常见的做法是 vite 代理（见第 18 节），生产同源部署通常不需要 CORS；
CORS 主要为**跨域直连后端**的场景（如独立的文档站、第三方接入）。

---

## 13. 服务器配置与生命周期

```go
f := fun.GetFun()

f.SetBodyLimit(64 << 20)                  // 请求体上限字节数（默认 fasthttp 4MB）
f.SetTimeouts(30*time.Second, 0, 60*time.Second) // read / write / idle；write 保持 0！
f.SetMaxConcurrency(4096)                 // 最大并发连接，0=不限制
f.CORS("https://app.example.com")

// 启动（阻塞）：
f.Start(8080)             // 等价 f.StartOn(":8080")
f.StartOn("127.0.0.1:9000")
```

**超时默认与注意：** 默认 read 60s / write 0 / idle 120s。`writeTimeout` 务必保持 0——
流式响应可能长时间推送，写超时会掐断连接（fasthttp 的 WriteTimeout 覆盖整个响应生命周期）。

**优雅停机：**

```go
go f.Start(8080)

// 信号处理：
quit := make(chan os.Signal, 1)
signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
<-quit

ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()
if err := f.Shutdown(ctx); err != nil {
    log.Println("shutdown:", err)
}
```

`Shutdown` 停止接受新连接，**等待在途请求（含流式响应）完成**或 ctx 超时；
服务仍在启动时等待监听就绪；ctx 提前结束返回其错误，可重试；未启动时为空操作。
重复调用 `Start` 直接 panic。

**多实例：** `fun.GetFun()` 返回进程级默认实例；测试或嵌入式场景需要隔离实例时用 `fun.New()`。

---

## 14. 日志

```go
fun.ConfigLogger(fun.Logger{
    Mode:           fun.FileMode,    // TerminalMode（默认）/ FileMode
    Level:          fun.InfoLevel,   // Panic < Error < Warn < Info < Debug < Trace（默认 Trace 全量）
    LogFilePath:    "./log",         // FileMode 必填
    MaxSizeFile:    64,              // 单文件最大 MB，0 不限制
    MaxNumberFiles: 30,              // 最多保留文件数
    ExpireLogsDays: 30,              // 保留天数
})
```

- 日志级别：`PanicLevel` / `ErrorLevel` / `WarnLevel` / `InfoLevel` / `DebugLevel` / `TraceLevel`，
  配置级别以下（含）输出——`InfoLevel` 输出 Panic/Error/Warn/Info。
- 输出 API：`fun.DebugLogger(...)` / `InfoLogger` / `WarnLogger` / `ErrorLogger` / `TraceLogger` / `PanicLogger`，
  变参拼接，自动带时间、级别、调用位置。
- **两种文件模式**：
  - `ConfigLogger`：每条日志重新打开文件——兼容外部轮转器（logrotate）与共享目录；
  - `ConfigLoggerWithFileReuse`：复用当前文件句柄，遇切日/达大小上限/重新配置才换文件——
    **性能更好**，但要求日志目录由当前进程独占、无外部轮转。
- 队列满时两种模式都同步写出，**不丢日志**；多进程间没有全局轮转锁。
- 配置读取有锁保护，运行期重新配置安全。

---

## 15. TypeScript 客户端

### 生成

```go
// cmd/gen/main.go（或任意一次性入口）
package main

import (
    "github.com/chiyilab/fun"
    "myapp/service"
)

func main() {
    f := fun.New()
    f.BindServiceForGen(&service.OrderSvc{})  // 关键：ForGen
    f.BindServiceForGen(&service.ChatSvc{})
    fun.SetOutput("./frontend/src/api")
    fun.GenCode(fun.GenTs{})
}
```

`go run ./cmd/gen` 后产物落在 `<out>/ts/`：

```
ts/
  client.ts        # Client 基类 + result<T> + 拦截器 + lossless JSON
  fun.ts           # api.create(url) 聚合入口
  orderSvc.ts      # 每服务一个文件，方法强类型
  createOrderDto.ts  # 每 DTO/View 一个类型文件
  orderStatus.ts   # 枚举
```

**为什么用 `BindServiceForGen` 而不是 `BindService`**：ForGen 只反射登记方法元信息，
**不触发任何依赖装配**——生成命令不需要数据库/Redis 在跑，CI 友好。
生成是确定性的：service/method/imports 全部排序，重复生成字节一致，可入 git diff 审查。

> 实际项目推荐用 fun-cli 的 `fun gen ts`（第 17 节）——它自动 AST 扫描绑定调用，
> 无需维护专用生成入口。

### 调用

```ts
import api from "./api/ts/fun";

const c = api.create("/api"); // vite 代理前缀；直连写完整 origin

// 普通调用
const r = await c.orderSvc.create({ sku: "x", count: 2 });
if (r.status === 0) {
    console.log(r.data.id); // 雪花 ID 是 BigInt，精度无损
}

// 流式调用
await c.chatSvc.chat({ prompt: "hi" }, (msg) => {
    console.log(msg); // 逐条到达
});
```

服务属性名首字母小写（`orderSvc`），方法名同服务端首字母小写。

### 每调用选项

```ts
const ctrl = new AbortController();
const r = await c.orderSvc.list({ signal: ctrl.signal });

// state：每请求字符串字典，随请求发往服务端 Ctx.State
await c.orderSvc.create(dto, { state: { token: t, epoch: myEpoch() } });
```

框架自身**不设任何请求/连接/空闲超时**——超时由调用方（AbortSignal）或网关（nginx）决定，
框架只负责把所有失败归一为 Result。

### 流式重连与看门狗（v1.3.6+）

```ts
await c.chatSvc.watch(
    () => ({ cursor: lastCursor() }),  // dto 传工厂函数：每次重连重新求值，刷新续传游标
    (msg) => { lastCursor = msg.cursor; render(msg); },
    {
        retry: { maxAttempts: Infinity, baseDelayMs: 500, maxDelayMs: 10000 }, // 指数退避 ×0.75~1.25 抖动
        idleTimeoutMs: 45000,  // 空闲看门狗：超时未收到任何字节（含心跳）判定流死亡走重连
    }
);
```

`retry` 默认关闭（与普通 request 语义一致）；开启后传输失败（status 4/5）自动重连。

### 拦截器

```ts
// 请求拦截器：可改 state（如注入 token/会话纪元）
c.addRequestInterceptor((svc, method, state, dto) => {
    state.token = getToken();
});

// 响应拦截器（四参上下文形态，推荐）：
c.addResponseInterceptor((svc, method, result, context) => {
    // context.requestState: 本请求 state 的只读快照
    // context.response?: 原生 Response（可读头与状态码）
    if (result.status === 2 && result.code === 4001) logout();
});
```

旧三参签名仍兼容。**所有失败路径**（网络错误、HTTP 非 200、HTML 错误页、非法 JSON、
取消、拦截器自身异常）统一归一为 Result 并必经响应拦截器——不存在绕过拦截器的错误通道。

### 大整数

超 2^53 的整数字面量自动解析为 **BigInt**（如雪花 ID）。注意 BigInt 与 number 混算会抛
TypeError，展示用 `String(id)`，比较用 `===` 前确认两侧类型。如需换成 json-bigint 库，
替换 `client.ts` 顶部两个自包含函数即可。

---

## 16. Go 客户端

微服务间互调生成 Go 客户端：

```go
fun.SetOutput("./api")
fun.GenCode(fun.GenGo{}) // 产物落 ./api/go/，package api
```

```
go/
  fun.go            # Client + Result + Request/Stream 泛型函数 + CreateApi
  order_svc.go      # 每服务一个强类型封装
  create_order_dto.go  # DTO（json tag camelCase）
  order_status.go   # 枚举常量
```

调用（生成的包名为 `api`）：

```go
import "example.com/myapp/api/go" // package api

c, err := api.CreateApi("http://order-svc:8080") // Api 聚合：各服务 + 内嵌 *Client
if err != nil { log.Fatal(err) }

// 普通调用：返回 Result[T]，error-only 方法返回 Result[Void]
r := c.OrderSvc.Create(api.CreateOrderDto{Sku: "x", Count: 2})
if r.Status == 0 {
    fmt.Println(*r.Data)
}

// 流式：消费直到通道关闭
ch, err := c.ChatSvc.Chat(api.ChatDto{Prompt: "hi"})
if err != nil { log.Fatal(err) } // 建流失败
for msg := range ch {
    fmt.Println(msg)
}

// 可取消流式（包级泛型函数）：提前退出务必 cancel
ctx, cancel := context.WithCancel(context.Background())
defer cancel()
messages, terminal, err := api.StreamWithContext[string](ctx, c.Client, "ChatSvc", "Chat", api.ChatDto{Prompt: "x"})
if err != nil { log.Fatal(err) }
for msg := range messages {
    if shouldStop(msg) {
        cancel() // 停止读取并释放响应体
        break
    }
}
if err := <-terminal; err != nil { /* 正常 EOF 为 nil；否则是取消/读错误/非法 NDJSON 行 */ }
```

客户端配置：

```go
c.SetState(map[string]string{"token": t})   // 每请求携带，服务端 Ctx.State 可读
c.SetHttpClient(&http.Client{Timeout: ...}) // 自定义底层 client
c.AddRequestInterceptor(func(svc, method string, dto any) error { ... })
c.AddResponseInterceptor(func(svc, method string, r api.Result[any]) error { ... })
```

生成的 Go 客户端与服务端同代：`encoding/json/v2` + jsontext 解码、大小写不敏感匹配、
nil slice 序列化为 `[]`——因此消费方同样需要 **Go 1.27+** 构建。

---

## 17. fun-cli 工具链

配套 CLI 独立成仓 [github.com/chiyilab/fun-cli](https://github.com/chiyilab/fun-cli)
（纯标准库，`go install` 即用）：

```bash
go install github.com/chiyilab/fun-cli/cmd/fun@latest
```

| 命令 | 作用 |
|---|---|
| `fun new <名\|模块路径>` | 脚手架：go.mod（依赖 fun v1.6.1）+ hello world + README，`go mod tidy` 后 `go run .` 即跑；`-local ../fun` 生成 replace 指向本地源码 |
| `fun gen [ts\|go]` | 客户端生成：AST 扫描 `BindService`/`BindServiceForGen` 调用，临时生成 `go test` 辅助文件采集元数据后即删——不需要数据库/Redis 在跑；`-o` 输出目录，`-from meta.json` 直接消费元数据（CI 友好） |
| `fun run` | 热更新：`.go`/`go.mod`/`go.sum` 变更自动重编译重启；编译失败保留旧进程 |
| `fun docs` | 在线 API 文档站：服务/方法树、DTO 参数表单、枚举下拉、State 注入、一键发送真实调测、NDJSON 流式逐行展示；源码变更自动重采元数据+重启后端+刷新页面；`-upstream` 指定后端、`-no-run` 复用已运行后端、`-addr` 改监听（默认 127.0.0.1:7788） |

- `gen`/`run`/`docs` 的产物与框架内置 `GenCode` **完全一致**（同一份模板）。
- 采集辅助测试的 fun 导入路径按项目 go.mod 自适应——新旧 module 路径项目均可。
- 多包项目（多个 main 入口分别绑定不同服务）：元数据自动取**并集**（v1.5.1+），
  重复绑定的服务自然去重。
- `fun docs` 的方法说明与字段备注可在页面编辑，保存到 `fun-docs-edits.json`（`-edits` 改路径）。

---

## 18. 部署建议

**vite 开发代理**（前端 `/api` 前缀转发到后端）：

```ts
// vite.config.ts
server: {
  proxy: {
    "/api": {
      target: "http://127.0.0.1:8080",
      rewrite: (p) => p.replace(/^\/api/, ""), // /api/cell → /cell
    },
  },
}
```

**生产同源部署（nginx）：**

```nginx
location /api/ {
    proxy_pass http://127.0.0.1:8080/;  # 尾斜杠把 /api 前缀剥掉
    proxy_http_version 1.1;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    # 流式必需：关缓冲、长读超时
    proxy_buffering off;
    proxy_read_timeout 3600s;
}
```

要点：

- **流式端点必须 `proxy_buffering off`**，否则 NDJSON 被 nginx 攒批，失去实时性。
- fun 服务端不设应用层超时（见第 15 节）——超时策略在 nginx/网关层统一控制。
- `X-Forwarded-For` 透传后，`Ctx.Ip` 自动解析真实客户端 IP（跳过私网段）。
- 跨域直连（无同源代理）场景才需要 `f.CORS(...)` 白名单。

---

## 19. FAQ / 常见坑

**Q: DTO 里用 `int` / `float64` / `map` 为什么启动就 panic？**
类型系统刻意的。int 位宽不定、float 精度不可控、map 无 schema 无法生成强类型客户端。
用 `int64` / string 传小数 / 具名 struct。

**Q: 报 "must be a pointer or have a corresponding field"？**
非指针非切片字段是必传项，客户端漏传或传了 null。要么补传，要么把字段改成 `*T` 表示可空。

**Q: 客户端 method not found？**
方法首字母小写不注册（Go 导出规则）；或服务没 Bind；或 serviceName/methodName 拼错。

**Q: 流式客户端一直挂着不结束？**
服务端忘记 `st.Close()`。Send 循环要检查 error（断连后返回非 nil），否则 goroutine 泄漏。

**Q: 流式在 nginx 后没有实时性 / 一段时间后莫名断开？**
开 `proxy_buffering off`；检查中间盒空闲超时——服务端 25s 心跳通常足够，
特殊情况客户端可开 `idleTimeoutMs` 看门狗 + `retry` 重连。

**Q: 生成客户端时报数据库连不上？**
用了 `BindService` 而不是 `BindServiceForGen`。生成只应反射元信息，不装配基础设施。
（用 fun-cli 的 `fun gen` 无此问题。）

**Q: 前端拿到雪花 ID 精度不对？**
当前版本生成的 TS 客户端内置 lossless 解析，大整数自动转 BigInt。确认你用的是最新生成的
`client.ts`，且不要把 BigInt 当 number 运算。

**Q: 请求 JSON 里有重复键/非法 UTF-8 报错？**
v1.5+ JSON v2 严格校验的预期行为，修客户端。

**Q: 服务里能放共享状态吗？**
不要。每请求新建服务实例。共享状态走 `Wired[T]` 单例 + 注入。

**Q: Guard 里怎么把用户信息传给业务方法？**
`ctx.RequestCtx.SetUserValue("uid", uid)` 写入；业务方法 `s.RequestCtx.UserValue("uid")` 读取。

**Q: 能跑在 net/http 或 gin 里吗？**
不能，fun 深度绑定 fasthttp（这正是它快的原因之一）。混合场景用 `BindRoute` 或反向代理分流。

---

## 20. 版本沿革

| 版本 | 要点 |
|---|---|
| v1.1.0 | BindRoute 自定义 GET/POST 路由 |
| v1.3.0 | 通配符路由 `/prefix/*`，`RouteCtx.Wildcard` |
| v1.3.1 | TS 客户端可靠性：所有失败统一归一为 Result 并必经响应拦截器 |
| v1.3.2 | 每请求上下文（request/stream options + `state`）；免基础设施生成 `BindServiceForGen` |
| v1.3.3 | `SetBodyLimit`：大体积 multipart 上传 |
| v1.3.4 | 错误通道 API、正确性修复与服务端加固 |
| v1.3.5 | `CORS` 来源白名单，覆盖 `/cell` 与全部自定义路由 |
| v1.3.6 | 流式可靠性：服务端 25s 心跳；TS 客户端原生重连 + 空闲看门狗 |
| v1.3.7 | `OnClose` 可在 return 前同步注册，消除死锁 |
| v1.4.0/v1.4.1 | `Stream[T]` 泛型化 |
| v1.4.2 | 修复流方法 dto 参数名重复注解的非法 TS |
| v1.4.3 | `Ctx.Ip` 解析 XFF 从右向左跳过私网段 |
| v1.4.4 | module 迁移 `github.com/chiyiyilab/fun` |
| v1.5.0 | **Go 1.27 + `encoding/json/v2`**：DTO 原始字节解码、token 级键名小写化；重复键/非法 UTF-8 严格报错 |
| v1.6.0 | RPC 派发/DTO 校验/JSON 编码/通配路由/代码生成性能优化；新增 `StreamWithContext` 与 `ConfigLoggerWithFileReuse`；修复启停、流式清理与指针切片生成 |
| v1.6.1 | module 迁移 `github.com/chiyilab/fun`（GitHub 账号改名） |

---

## 交流群

QQ 群：**605067997**
