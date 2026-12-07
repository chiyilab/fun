# fun 框架（github.com/chiyilab/fun）使用文档

> 适用版本：**v1.6.1**，要求 Go 1.27 或更高版本。基于 fasthttp 的单端点 RPC 框架，
> 自带依赖注入、Guard 鉴权、NDJSON 流式响应、自定义路由与 Go / TypeScript 客户端生成。
> Go module 路径 `github.com/chiyilab/fun`（v1.6.1 起；GitHub 账号改名所致，
> 历史路径 `github.com/chiyiyilab/fun`（v1.4.4–v1.6.0）与
> `github.com/cyi-cc/fun`（≤v1.4.3）经重定向仍可拉取）。

## 版本沿革

| 版本 | 要点 |
|---|---|
| v1.1.0 | BindRoute 自定义 GET/POST 路由（回调、健康检查） |
| v1.3.0 | BindRoute 通配符路由 `/prefix/*`，`RouteCtx.Wildcard` 取剩余路径 |
| v1.3.1 | TS 客户端可靠性：所有失败统一归一为 Result 并经过响应拦截器 |
| v1.3.2 | 每请求上下文（request/stream options + `state`）与免基础设施的生成期注册 `BindServiceForGen` |
| v1.3.3 | 新增 `SetBodyLimit`：自定义路由可放宽请求体上限，支持大体积 multipart 上传 |
| v1.3.4 | 错误通道 API、正确性修复与服务端加固 |
| v1.3.5 | 新增 `CORS`：来源白名单按需放行，预检 204 直答，覆盖 `/cell` 与全部自定义路由 |
| v1.3.6 | 流式长连接可靠性：服务端 25s 空行心跳；TS 客户端原生重连（dto 工厂刷新游标 + 指数退避）与空闲看门狗（`retry` / `idleTimeoutMs`，默认关闭） |
| v1.3.7 | 流式 `OnClose` 可在方法 return `*Stream[T]` 之前同步注册，消除注入循环等待死锁 |
| v1.4.0/v1.4.1 | `Stream` 泛型化：`Stream[T]` 消息类型由类型实参声明 |
| v1.4.2 | 修复生成器：流方法 dto 参数名重复注解产生非法 TS（`dto: dto:T`） |
| v1.4.3 | `Ctx.Ip` 解析 X-Forwarded-For 时从右向左跳过私网段，取真实客户端 IP |
| v1.4.4 | Go module 迁移至 `github.com/chiyiyilab/fun` |
| v1.6.1 | Go module 迁移至 `github.com/chiyilab/fun`（GitHub 账号改名） |
| v1.5.0 | 升级至 Go 1.27，服务端迁移到 `encoding/json/v2` |
| v1.6.0 | 优化 RPC 派发、DTO 校验、JSON/NDJSON 编码、通配路由与代码生成；修复 JSON 响应、启停、流式清理和指针切片生成；新增 `StreamWithContext` 与 `ConfigLoggerWithFileReuse` |

## 1. 启动与服务注册

```go
func main() {
    f := fun.GetFun()
    f.BindService(&UserSvc{}, &AuthGuard{}) // 服务级 Guard 可选
    f.BindGuard(&LogGuard{})                // 全局 Guard

    cfg := fun.Wired[config.Config]() // 创建/获取单例（触发 DI）
    go f.Start(cfg.ListenPort())      // fasthttp 监听，RPC 只响应 POST /cell
}
```

- 服务结构体嵌入 `fun.Ctx` + 依赖字段（指针结构体字段自动装配）。
- **每请求新建服务实例**并注入依赖，服务内不放共享状态。
- 方法签名三种：`() error`、`(dto) (T, error)`、`(dto) (*fun.Stream[T], error)`。
  流式消息类型由 `Stream[T]` 的类型实参声明（`Stream[any]` 为任意消息流）。
- 只有导出方法成为端点，注册名 `服务名.方法名`。

## 2. DTO 规则（违反即注册期 panic）

- 允许：定宽整型（int8…int64、uint8…uint64）、string、bool、具名 struct、slice、指针。
- **不支持**：普通 `int`/`uint`、float、map、any/interface、匿名结构体、私有字段。
- 非指针且非 slice 字段必传且非 null；可空字段一律 `*T`；小数用字符串传。
- 枚举：`uint8` 底线 + `Names() []string`（可选 `DisplayNames()`）。
- 响应所有键递归转首字母小写，前端直接 camelCase 取值。

## 3. 线协议与 Result

请求：`POST /cell`，body `{"serviceName","methodName","data","state"}`。

```ts
export type result<T> = {
  id?: string; code?: number; data?: T; msg?: string; status: number
}
```

- `status`：`0` 成功；`1` 框架/协议/基础设施失败；`2` 业务失败（`fun.Error(code,msg)`）；
  `4` 外部请求失败或调用方取消；`5` 明确的外部超时失败。
- 业务错误：`return nil, fun.Error(4001, "登录失败")` —— code/msg 原样透传。
- 成功空 slice 序列化为 `[]`；`data` 为 nil 时整个字段省略。
- `Ctx.State`（map[string]string）请求往返透传；`Ctx.Ip` 已解析客户端 IP
  （v1.4.3+ 解析 X-Forwarded-For 时从右向左跳过私网/回环段）。

## 4. Guard（v1.3.2 无变化，推荐用法见 vividai）

```go
func (g *AuthGuard) Guard(ctx fun.Ctx) { /* 校验失败 panic(fun.Error(...)) */ }
f.BindService(&AdminSvc{}, &AuthGuard{})
```

Guard 也是 Box，字段自动注入；panic 被框架兜底转错误响应。
vividai 的用法：**显式端点策略表**（缺省拒绝）+ Guard 从 HttpOnly Cookie 读会话，
并把校验结果经 `RequestCtx.SetUserValue` 传给服务层做对象级授权。

## 5. 自定义路由（v1.3.0+）

```go
f.BindRoute("GET", "/image/*", func(c *fun.RouteCtx) error {
    key := c.Wildcard            // /image/ 之后的剩余路径
    c.RequestCtx.WriteString("…") // 纯文本直写；返回 nil 框架不再写
    return fun.Error(4001, "…")   // 或统一 Result 错误
})
```

- 精确路由优先于通配符；`/cell` 保留；方法大小写不敏感。
- 查询参数与 form 表单合并进 `c.Param(name)`；`Param` 只解析
  `application/x-www-form-urlencoded`，multipart 不合并。
- **multipart/大请求体（v1.3.3+）**：默认请求体上限为 fasthttp 的 4MB。大体积
  multipart 上传用 `SetBodyLimit` 在 `Start` 前放宽，处理器里经 `c.RequestCtx`
  直接读 multipart 内容（如 `c.RequestCtx.MultipartForm()`）：

```go
f.SetBodyLimit(64 << 20) // 64MB；0 或负数恢复 fasthttp 默认 4MB
f.BindRoute("POST", "/upload", func(c *fun.RouteCtx) error {
    c.RequestCtx.WriteString("…")
    return nil
})
```

## 6. CORS 跨域

```go
f.CORS("https://a.com", "https://b.com") // Start 前调用，可变参数白名单
```

- **按需放行**：请求 Origin 命中白名单（大小写不敏感）才回显该来源并允许
  携带凭据（`Access-Control-Allow-Credentials: true`）；未命中不附加任何
  CORS 头，交给浏览器自然拦截。
- **覆盖全部端点**：`/cell`、自定义路由与通配路由统一生效；预检请求
  （OPTIONS + `Access-Control-Request-Method`）由框架直接以 204 应答，
  不进入业务处理；请求头按 `Access-Control-Request-Headers` 回显，
  预检结果缓存 24h。
- 未调用 `CORS` 则不附加任何跨域头，行为与之前完全一致。

## 7. 流式响应（NDJSON）

```go
st := &fun.Stream[string]{}
go func() {
    for _, chunk := range chunks {
        if st.Send(chunk) != nil { return } // 连接断开
    }
    st.Close() // 必须关闭
}()
return st, nil
```

`Content-Type: application/x-ndjson`，每行一个 JSON；合法零消息流正常结束；
业务出错在建流前返回普通 Result。可在 `return st, nil` 前同步调用 `st.OnClose(cb)` 注册清理回调。
业务主动 `Close` 会在关闭消息通道后同步执行回调；框架检测到写入失败或取消建流时会异步执行回调，
不阻塞响应结束。客户端断连可能要等到下一次写入或心跳才被服务端检测到。

生成的 Go 客户端保留原流式方法；如果可能提前停止消费，使用 `api.StreamWithContext`：

```go
ctx, cancel := context.WithCancel(parentCtx)
defer cancel()
messages, terminal, err := api.StreamWithContext[string](ctx, client, "ChatSvc", "Watch")
if err != nil {
    return err // 建流失败
}
for msg := range messages {
    if shouldStop(msg) {
        cancel() // 提前退出时停止读取并释放响应体
        return nil
    }
}
return <-terminal // 正常 EOF 返回 nil；否则是取消、读错误或非法 NDJSON 行
```

## 8. TS 客户端生成与请求上下文（v1.3.2 核心）

```go
f := fun.GetFun()
f.BindServiceForGen(&UserSvc{}) // 生成期专用：只反射注册方法，不装配任何基础设施
fun.SetOutput("./frontend/src/api")
fun.GenCode(fun.GenTs{})
```

- `BindServiceForGen` 不触发 Box 装配，生成命令**不需要数据库/Redis 在运行**。
- 生成确定性：service/method/imports 全部源端排序，重复生成字节一致。
- 产物固定落在 `<out>/ts/` 子目录（用 `GenGo` 则是 `<out>/go/`）：
  `client.ts`（Client + `result<T>`）、每服务一个 `<service>.ts`、DTO/View 类型、
  `fun.ts`（`api.create(url)` 聚合入口，服务属性首字母小写）。
  需要拍平到目录根时，生成后自行把文件从 `ts/` 上移一层。

### 每调用选项（v1.3.2）

```ts
export type RequestOptions = { signal?: AbortSignal; state?: Record<string, string> }
export type StreamOptions  = { signal?: AbortSignal; state?: Record<string, string> }

const r = await c.userSvc.profile({ signal: ctrl.signal })
c.chatSvc.chat(dto, msg => {...}, { signal: ctrl.signal })
```

- 调用方可传 `AbortSignal`；**框架自身不设任何请求/连接/空闲超时定时器**，
  超时由调用方或网关（nginx）决定，框架只负责把失败归一为 Result。
- `state` 为每请求字符串字典：请求拦截器可写入（如会话纪元、请求标识），
  响应拦截器经 `context.requestState` 只读快照取回。

### 拦截器（v1.3.2 四参上下文形态）

```ts
c.addRequestInterceptor((svc, m, state) => { state.epoch = myEpoch() })

c.addResponseInterceptor((svc, m, result, context) => {
  // context.requestState: Readonly<Record<string,string>>
  // context.response?: Response   —— 原生 Response（头、状态码可读）
})
```

旧三参签名仍兼容。所有失败（网络、HTTP、HTML、非法 JSON、取消、拦截器异常）
统一归一为 Result 并**必经响应拦截器**，不存在绕过拦截器的错误路径。

## 9. fun-cli：脚手架 / 生成 / 热更新 / 文档站

配套 CLI 独立成仓 [github.com/chiyilab/fun-cli](https://github.com/chiyilab/fun-cli)
（module `github.com/chiyilab/fun-cli`，纯标准库，`go install` 即用）：

```bash
go install github.com/chiyilab/fun-cli/cmd/fun@latest
```

| 命令 | 作用 |
|---|---|
| `fun new <名\|模块路径>` | 脚手架：生成 go.mod（依赖 fun v1.4.4）+ hello world 服务 + README，`go mod tidy` 后即可 `go run .`；`-local ../fun` 生成 replace 指向本地源码 |
| `fun gen [ts\|go]` | 客户端生成：AST 扫描 `BindService`/`BindServiceForGen` 调用，在对应包目录临时生成 `go test` 辅助文件采集元数据后即删——不需要数据库/Redis 在跑；`-o` 指定输出目录，`-from meta.json` 直接消费元数据（CI 友好） |
| `fun run` | 热更新：`.go`/`go.mod`/`go.sum` 变更自动重编译重启，编译失败保留旧进程 |
| `fun docs` | API 文档站：服务/方法树、DTO 参数表单、State 键值注入、一键发送在线调测，NDJSON 流式逐行展示；源码变更自动重采元数据 + 重启后端 + 页面刷新；`-upstream` 指定后端、`-no-run` 复用已运行后端 |

- `gen`/`run`/`docs` 产物与框架内置 `GenCode` 完全一致（同一份模板）；
  采集辅助测试里的 fun 导入路径按项目 go.mod 自适应——新项目
  `github.com/chiyilab/fun`、旧项目 `github.com/cyi-cc/fun` 均可。
- `fun docs` 的方法说明与字段备注可在页面编辑，自动保存到
  `fun-docs-edits.json`（`-edits` 改路径）；默认监听 `127.0.0.1:7788`。

## 10. 依赖注入（box.go）

- `fun.Wired[T]()`：按 `*T` 建单例；先注入 `fun:"auto"` 字段（缺则递归创建），
  再调 `New()`（无参；连接类资源在此初始化，失败可 log.Fatalf）。
- 启动顺序：先 `Wired` 基础配置/平台单例，再 `BindService`。

## 11. 常见坑

- DTO 用普通 `int`/float/map → 注册期 panic；用 int64/字符串/指针。
- 非指针字段漏传 → 运行期 "must be a pointer or have a corresponding field"。
- 流式忘记 `Close()` → 客户端挂起；连接断开后 `Send` 返回 error，循环须检查。
- 方法首字母小写 = 不注册；客户端报 method not found。
- vite 代理需重写前缀：`/api/cell → /cell`；或服务端 `f.CORS` 加白名单放开浏览器直连。
- 生成用 `BindService`（而非 `BindServiceForGen`）会把基础设施拉起来 —— 生成命令请用后者。

## 12. 文件日志性能

日志目录只由当前进程写入、且没有外部轮转器时，可使用
`fun.ConfigLoggerWithFileReuse(fun.Logger{Mode: fun.FileMode, Level: fun.InfoLevel, LogFilePath: "./log"})`。
它复用当前文件句柄，遇到切日、达到大小上限或重新配置时才更换文件。
共享目录或使用外部轮转时，继续用 `fun.ConfigLogger`（逐条打开文件）；多进程之间没有全局轮转锁。
两种模式均保留队列满时同步写出的行为，不因队列满而主动丢弃日志。

## 13. 交流群

QQ 群：**605067997**
