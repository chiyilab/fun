package fun

import (
	"bytes"
	json "encoding/json/v2"
	"encoding/json/jsontext"
	"io"
	"net"
	"reflect"

	"github.com/valyala/fasthttp"
)

// Ctx 请求上下文。
// 命名持有 *fasthttp.RequestCtx（非嵌入），避免其方法集提升到服务上，
// 辅助方法全部小写，保证服务方法集只含业务方法。
type Ctx struct {
	Ip          string
	State       map[string]string
	MethodName  string
	ServiceName string
	Data        *map[string]any
	RequestCtx  *fasthttp.RequestCtx

	// rawData 请求 data 字段的原始 JSON 字节（HTTP 路径填充）。
	// 业务 DTO 解码优先用它：不经 map[string]any 的 float64 往返，大整数无精度丢失
	rawData []byte
}

var ctxType = reflect.TypeFor[Ctx]()

func (c *Ctx) path() string                { return string(c.RequestCtx.Path()) }
func (c *Ctx) isPost() bool                { return c.RequestCtx.IsPost() }
func (c *Ctx) postBody() []byte            { return c.RequestCtx.PostBody() }
func (c *Ctx) remoteIP() net.IP            { return c.RequestCtx.RemoteIP() }
func (c *Ctx) setStatusCode(code int)      { c.RequestCtx.SetStatusCode(code) }
func (c *Ctx) write(p []byte) (int, error) { return c.RequestCtx.Write(p) }

// send 写回响应，嵌套对象键统一转小写（兼容 TS/大小写敏感客户端）
func (c *Ctx) send(result Result[any]) {
	data, err := json.Marshal(result)
	if err != nil {
		c.sendError(err)
		return
	}
	out, err := lowerKeysFromJSON(data)
	if err != nil {
		_, _ = c.write(data)
		return
	}
	_, _ = c.write(out)
}

// lowerKeysFromJSON 流式把 JSON 对象成员名首字母转小写：
// token 级透传不经过 any 中转，数字字面量原样保留——
// int64 超过 2^53 不丢精度（9007199254740993 不会变 ...992）。
// 代价是成员顺序保持原样（v1 的 map 中转会排序键）。
func lowerKeysFromJSON(data []byte) ([]byte, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	var buf bytes.Buffer
	// AllowDuplicateNames：成员名小写化后可能撞名（Name/name），透传而非报错
	enc := jsontext.NewEncoder(&buf, jsontext.AllowDuplicateNames(true))

	type frame struct {
		obj        bool // 对象帧需跟踪成员名位置
		expectName bool // 对象帧内：true 表示下一个 token 应是成员名
	}
	var stack []frame

	for {
		tok, err := dec.ReadToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch tok.Kind() {
		case jsontext.KindEndObject, jsontext.KindEndArray:
			// 结束 token 完成父级中的一个值：对象父级回到期望成员名
			if n := len(stack); n > 0 {
				stack = stack[:n-1]
				if n > 1 && stack[n-2].obj {
					stack[n-2].expectName = true
				}
			}
		case jsontext.KindBeginObject:
			stack = append(stack, frame{obj: true, expectName: true})
		case jsontext.KindBeginArray:
			stack = append(stack, frame{})
		default:
			if n := len(stack); n > 0 && stack[n-1].obj {
				if stack[n-1].expectName && tok.Kind() == jsontext.KindString {
					// 成员名：解码后首字母小写，重建为合法字符串 token
					tok = jsontext.String(firstLetterToLower(tok.String()))
					stack[n-1].expectName = false
				} else {
					// 对象内标量值完成一个成员
					stack[n-1].expectName = true
				}
			}
		}
		if err := enc.WriteToken(tok); err != nil {
			return nil, err
		}
	}
	// Encoder 按流式约定在顶层值后补换行，单文档场景去掉
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// sendError 写回错误响应
// 业务 Error() 构造的 Result[any] 原样透传保留 Code/Msg/Status，普通 error 包成错误响应
func (c *Ctx) sendError(err error) {
	if result, ok := err.(Result[any]); ok {
		c.send(result)
		return
	}
	c.send(callError(err))
}
