package fun

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"net"
	"reflect"
	"sync"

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

	closeStream func() func() // 流式方法成功返回后由 invoke 填充。
}

var ctxType = reflect.TypeFor[Ctx]()

func (c *Ctx) path() string                { return string(c.RequestCtx.Path()) }
func (c *Ctx) isPost() bool                { return c.RequestCtx.IsPost() }
func (c *Ctx) postBody() []byte            { return c.RequestCtx.PostBody() }
func (c *Ctx) remoteIP() net.IP            { return c.RequestCtx.RemoteIP() }
func (c *Ctx) setStatusCode(code int)      { c.RequestCtx.SetStatusCode(code) }
func (c *Ctx) write(p []byte) (int, error) { return c.RequestCtx.Write(p) }

// send 写回响应，嵌套对象键统一转小写（兼容 TS/大小写敏感客户端）。
func (c *Ctx) send(result Result[any]) {
	if result.Status == successCode && result.Code == nil && result.Data == nil && result.Msg == nil {
		_, _ = c.RequestCtx.WriteString(`{"status":0}`)
		return
	}
	data, err := json.Marshal(result)
	if err != nil {
		c.sendError(err)
		return
	}
	if result.Data != nil && !wireScalar(*result.Data) {
		work := acquireLowerKeys(data)
		if out, err := work.transform(); err == nil {
			_, _ = c.write(out)
			work.release()
			return
		}
		work.release()
	}
	_, _ = c.write(data)
}

// 内建标量不含对象键，也没有自定义 JSON 编码。
func wireScalar(v any) bool {
	switch v.(type) {
	case nil, bool, string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, uintptr, float32, float64:
		return true
	default:
		return false
	}
}

// lowerKeysFromJSON 流式把 JSON 对象成员名首字母转小写：
// token 级透传不经过 any 中转，数字字面量原样保留——
// int64 超过 2^53 不丢精度（9007199254740993 不会变 ...992）。
// 代价是成员顺序保持原样（v1 的 map 中转会排序键）。
func lowerKeysFromJSON(data []byte) ([]byte, error) {
	work := acquireLowerKeys(data)
	defer work.release()
	out, err := work.transform()
	return bytes.Clone(out), err
}

type lowerKeysWork struct {
	reader bytes.Reader
	buf    bytes.Buffer
	dec    jsontext.Decoder
	enc    jsontext.Encoder
	input  int
}

var lowerKeysPool = sync.Pool{New: func() any { return new(lowerKeysWork) }}
var allowDuplicateNames = jsontext.AllowDuplicateNames(true)

func acquireLowerKeys(data []byte) *lowerKeysWork {
	w := lowerKeysPool.Get().(*lowerKeysWork)
	w.input = len(data)
	w.reader.Reset(data)
	w.dec.Reset(&w.reader)
	// 转键后可能撞名（Name/name），保留两个字段。
	w.enc.Reset(&w.buf, allowDuplicateNames)
	return w
}

func (w *lowerKeysWork) release() {
	// 大响应的编解码缓存不长驻池；reader 不持有业务响应。
	if w.input > 64<<10 || w.buf.Cap() > 64<<10 {
		return
	}
	w.reader.Reset(nil)
	w.buf.Reset()
	lowerKeysPool.Put(w)
}

func (w *lowerKeysWork) transform() ([]byte, error) {
	type frame struct {
		obj        bool
		expectName bool
	}
	var frames [16]frame
	stack := frames[:0]

	for {
		tok, err := w.dec.ReadToken()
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
		if err := w.enc.WriteToken(tok); err != nil {
			return nil, err
		}
	}
	// Encoder 按流式约定在顶层值后补换行，单文档场景去掉
	return bytes.TrimRight(w.buf.Bytes(), "\n"), nil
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
