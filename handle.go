package fun

import (
	"bufio"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"runtime/debug"
	"time"

	"github.com/valyala/fasthttp"
)

// unmarshalCaseInsensitive v2 默认大小写敏感匹配；
// fun 线协议沿用 v1 习惯：JSON camelCase 键匹配 Go PascalCase 字段
var unmarshalCaseInsensitive = json.MatchCaseInsensitiveNames(true)

// handle 处理 HTTP 请求：先匹配自定义路由（BindRoute 精确/通配），未命中走 /cell RPC
func (f *Fun) handle(fastCtx *fasthttp.RequestCtx) {
	ctx := &Ctx{RequestCtx: fastCtx}
	defer f.handlePanic(ctx)

	// CORS 置于路由之前：预检请求在此直接应答，实际请求附加跨域头后继续正常分发
	if f.handleCors(fastCtx) {
		return
	}

	path := string(fastCtx.Path())
	if len(f.routes) != 0 || len(f.wildcardRoutes) != 0 {
		method := string(fastCtx.Method())
		if r, ok := f.routes[method+" "+path]; ok {
			f.handleRoute(fastCtx, r, "")
			return
		}
		if routes := f.wildcardRoutes[method]; routes != nil {
			if r, rest, ok := routes.match(path); ok {
				f.handleRoute(fastCtx, r.route, rest)
				return
			}
		}
	}

	if path != "/cell" {
		ctx.setStatusCode(fasthttp.StatusNotFound)
		return
	}
	if !ctx.isPost() {
		ctx.setStatusCode(fasthttp.StatusMethodNotAllowed)
		return
	}

	body := ctx.postBody()
	// Data 以原始字节保存：校验用解码后的 map，业务 DTO 解码用原始字节，
	// 大整数不经过 float64 往返，避免 int64 精度丢失
	var requestInfo RequestInfo[jsontext.Value]
	if err := json.Unmarshal(body, &requestInfo, unmarshalCaseInsensitive); err != nil {
		ctx.send(internalError("invalid request body", err))
		return
	}
	requestInfo.MethodName = firstLetterToUpper(requestInfo.MethodName)
	requestInfo.ServiceName = firstLetterToUpper(requestInfo.ServiceName)
	if requestInfo.MethodName == "" || requestInfo.ServiceName == "" {
		ctx.sendError(errEmptyFields)
		return
	}

	ctx.Ip = clientIP(fastCtx)
	ctx.State = requestInfo.State
	ctx.MethodName = requestInfo.MethodName
	ctx.ServiceName = requestInfo.ServiceName
	if requestInfo.Data != nil {
		var dataMap map[string]any
		if err := json.Unmarshal(*requestInfo.Data, &dataMap, unmarshalCaseInsensitive); err != nil {
			ctx.send(internalError("invalid request data", err))
			return
		}
		if dataMap != nil { // "data": null 视为未提供数据
			ctx.Data = &dataMap
			ctx.rawData = *requestInfo.Data
		}
	}

	// 流式方法：响应保持打开，以 NDJSON 行推送（Streamable HTTP）
	// streamCh != nil 表示流式方法；业务返回的 *Stream[T] 在 invoke 内完成注入
	var streamCh chan any
	var streamDone chan struct{}

	result, err := f.invoke(ctx, &streamCh, &streamDone)
	if err != nil {
		ctx.sendError(err)
		return
	}
	if streamCh != nil {
		fastCtx.Response.Header.SetContentType("application/x-ndjson")
		fastCtx.Response.Header.Set("Cache-Control", "no-cache")
		fastCtx.Response.Header.Set("Connection", "keep-alive")
		fastCtx.SetBodyStreamWriter(func(w *bufio.Writer) {
			// 流式写出运行在 fasthttp 的写出 goroutine 上，handle 的 defer 兜不住：
			// 这里必须自行 recover，否则业务 Send 的值 MarshalJSON panic 会击穿进程。
			defer finishStream(streamDone, ctx.closeStream)
			defer func() {
				if v := recover(); v != nil {
					ErrorLogger(fmt.Sprintf("fun: stream writer panic (%s.%s): %v", ctx.ServiceName, ctx.MethodName, v), "\n"+string(debug.Stack()))
				}
			}()

			// 空闲心跳：业务长时间不 Send 时周期写一个空行。NDJSON 解析器
			// 跳过空行（业务无感知），字节能让 NAT/CDN 的空闲计时器归零。
			// 25s 需小于常见中间盒阈值（移动 CGNAT 约 60s、CDN 约 120s）。
			heartbeat := time.NewTicker(25 * time.Second)
			defer heartbeat.Stop()
			for {
				select {
				case message, ok := <-streamCh:
					if !ok {
						return
					}
					if writeNDJSON(w, message) != nil {
						return
					}
				case <-heartbeat.C:
					if _, err := w.WriteString("\n"); err != nil || w.Flush() != nil {
						return
					}
				}
			}
		})
		return
	}
	ctx.send(result)
}

// writeNDJSON 保持每条消息独立刷新，避免首条消息等待批处理。
func writeNDJSON(w *bufio.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if wireScalar(value) {
		_, err = w.Write(data)
	} else {
		work := acquireLowerKeys(data)
		defer work.release()
		if out, lowerErr := work.transform(); lowerErr == nil {
			data = out
		}
		_, err = w.Write(data)
	}
	if err != nil {
		return err
	}
	if err := w.WriteByte('\n'); err != nil {
		return err
	}
	return w.Flush()
}

// handlePanic 兜底处理 panic：完整堆栈记日志；
// 业务以 panic 抛出的 fun.Error 原样透传，其余 panic 只回通用错误——
// panic 消息可能包含 SQL/内部路径等细节，不外泄给客户端
func (f *Fun) handlePanic(c *Ctx) {
	if v := recover(); v != nil {
		var err error
		if e, ok := v.(error); ok {
			err = e
		} else {
			err = fmt.Errorf("panic (%s.%s): %v", c.ServiceName, c.MethodName, v)
		}
		ErrorLogger(err.Error(), "\n"+string(debug.Stack()))
		var result Result[any]
		if errors.As(err, &result) {
			c.sendError(err)
			return
		}
		c.send(internalError("internal error", err))
	}
}

// invoke 按 "Service.Method" 查找并调用，返回成功结果
// 流式方法时，业务返回的 *Stream[T] 完成通道注入（streamCh/streamDone 被创建并填充）
// 预期错误（方法不存在、参数缺失、业务失败）以 error 返回，不 panic
func (f *Fun) invoke(c *Ctx, streamCh *chan any, streamDone *chan struct{}) (Result[any], error) {
	key := c.ServiceName + "." + c.MethodName
	method, ok := f.methods[key]
	if !ok {
		return Result[any]{}, errMethodNotFound
	}

	if err := f.callGuard(c, c.ServiceName); err != nil {
		return Result[any]{}, err
	}

	var args [2]reflect.Value
	nargs := 1
	if method.dtoType != nil {
		if c.Data == nil {
			return Result[any]{}, errDTORequired
		}
		if err := method.dtoPlan.validate(*c.Data, c.MethodName); err != nil {
			return Result[any]{}, err
		}
		dto := reflect.New(method.dtoType).Elem()
		// 优先按原始字节精确解码（不经 float64）；直接构造 Ctx 调 invoke（无 rawData）时回退 map 往返
		var decodeErr error
		if len(c.rawData) > 0 {
			decodeErr = json.Unmarshal(c.rawData, dto.Addr().Interface(), unmarshalCaseInsensitive)
		} else {
			decodeErr = convert(*c.Data, dto.Addr().Interface())
		}
		if decodeErr != nil {
			// 客户端只收通用提示；详细原因记服务端日志，不外泄 Go 类型等内部信息
			ErrorLogger("fun: decode request data ("+c.ServiceName+"."+c.MethodName+"): ", decodeErr.Error())
			return Result[any]{}, errInvalidData
		}
		args[1] = dto
		nargs = 2
	}

	// 每请求创建新实例并注入 Ctx/Box 依赖，避免并发共享实例
	instance := reflect.New(method.serviceType)
	f.serviceWired(instance.Elem(), method.fields, c)
	args[0] = instance
	values := method.function.Call(args[:nargs])
	return callResult(c, values, method, streamCh, streamDone)
}

// streamInjector 流句柄的注入协议面：*Stream[T] 对任意 T 都满足
type streamInjector interface {
	Inject(chan any, chan struct{})
	closeStream() func()
}

// callResult 将反射调用结果归一为 Result
// 兼容三种签名：(error)、(T, error)、(*Stream[T], error)
//   - 末位返回值是 error 且非 nil → 业务失败，返回 error
//   - *Stream[T] 签名：注入推送通道，数据全经流推送
func callResult(c *Ctx, values []reflect.Value, method methodInfo, streamCh *chan any, streamDone *chan struct{}) (Result[any], error) {
	if last := values[len(values)-1]; !last.IsNil() {
		if method.isStream {
			// 解除业务 goroutine 等待 Inject 的阻塞。
			injectCancelledStream(values[0])
		}
		err := last.Interface().(error)
		var result Result[any]
		if errors.As(err, &result) {
			return Result[any]{}, result
		}
		return Result[any]{}, err
	}

	if method.isStream {
		// (*Stream[T], error)：流固定在第 0 位
		s, ok := values[0].Interface().(streamInjector)
		if !ok || values[0].IsNil() {
			return Result[any]{}, errors.New("fun: method returned nil stream")
		}
		*streamCh = make(chan any)
		*streamDone = make(chan struct{})
		s.Inject(*streamCh, *streamDone)
		c.closeStream = s.closeStream
		return Result[any]{}, nil
	}

	if len(values) == 1 {
		// () error：无数据返回
		return Result[any]{}, nil
	}
	return success(values[0].Interface()), nil
}

// injectCancelledStream 业务出错时注入已取消的流通道，
// 使正在 Send/Close 上阻塞的业务 goroutine 立即解除并退出
func injectCancelledStream(value reflect.Value) {
	s, ok := value.Interface().(streamInjector)
	if !ok || value.IsNil() {
		return
	}
	done := make(chan struct{})
	s.Inject(make(chan any), done)
	finishStream(done, s.closeStream)
}

func finishStream(done chan struct{}, closeStream func() func()) {
	close(done)
	if cb := closeStream(); cb != nil {
		// 清理回调不能阻塞 writer 退出或建流错误的返回。
		go func() {
			defer func() {
				if v := recover(); v != nil {
					ErrorLogger(fmt.Sprintf("fun: stream OnClose panic: %v", v), "\n"+string(debug.Stack()))
				}
			}()
			cb()
		}()
	}
}

// convert 将数据转为 JSON 再反序列化到目标类型，避免手写字段映射
func convert(from any, to any) error {
	data, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, to, unmarshalCaseInsensitive)
}
