package fun

import (
	"strings"
	"testing"

	"github.com/valyala/fasthttp"
)

type BenchRPCDto struct {
	Id   int64
	Tags []string
}

type BenchRPCSvc struct{}

func (*BenchRPCSvc) Ping() error { return nil }

func (*BenchRPCSvc) Echo(dto BenchRPCDto) (BenchRPCDto, error) { return dto, nil }

// BenchmarkRPC 测量 /cell 的完整框架处理路径，不含 TCP 和业务 I/O。
func BenchmarkRPC(b *testing.B) {
	f := newFun()
	if err := f.BindService(&BenchRPCSvc{}); err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"NoDTO", `{"serviceName":"BenchRPCSvc","methodName":"Ping"}`, `"status":0`},
		{"DTOEcho", `{"serviceName":"BenchRPCSvc","methodName":"Echo","data":{"id":9007199254740993,"tags":["a","b"]}}`, `"id":9007199254740993`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			ctx := &fasthttp.RequestCtx{}
			ctx.Request.Header.SetMethod(fasthttp.MethodPost)
			ctx.Request.SetRequestURI("/cell")
			ctx.Request.SetBodyString(tc.body)
			f.handle(ctx)
			if body := string(ctx.Response.Body()); ctx.Response.StatusCode() != fasthttp.StatusOK || !strings.Contains(body, tc.want) {
				b.Fatalf("unexpected benchmark response: %d %s", ctx.Response.StatusCode(), body)
			}
			b.ReportAllocs()
			for b.Loop() {
				ctx.Response.Reset()
				f.handle(ctx)
			}
		})
	}
}
