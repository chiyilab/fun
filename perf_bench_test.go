package fun

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/valyala/fasthttp"
)

type BenchPerfBox struct{ Name string }
type BenchPerfGuard struct{}

func (*BenchPerfGuard) Guard(Ctx) error { return nil }

type BenchPerfSvc struct {
	Ctx
	Box *BenchPerfBox `fun:"auto"`
}

func (s *BenchPerfSvc) Ping() (string, error) { return s.Box.Name + s.State["name"], nil }

func BenchmarkRPCWired(b *testing.B) {
	f := newFun()
	if err := f.BindService(&BenchPerfSvc{}, &BenchPerfGuard{}); err != nil {
		b.Fatal(err)
	}
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod(fasthttp.MethodPost)
	ctx.Request.SetRequestURI("/cell")
	ctx.Request.SetBodyString(`{"serviceName":"BenchPerfSvc","methodName":"Ping","state":{"name":"ok"}}`)
	f.handle(ctx)
	if got := string(ctx.Response.Body()); !strings.Contains(got, `"data":"ok"`) {
		b.Fatalf("unexpected response: %s", got)
	}
	b.ReportAllocs()
	for b.Loop() {
		ctx.Response.Reset()
		f.handle(ctx)
	}
}

func BenchmarkResponseEncoding(b *testing.B) {
	for _, tc := range []struct {
		name string
		data any
	}{
		{"Scalar", "hello"},
		{"Object", BenchRPCDto{Id: 9007199254740993, Tags: []string{"a", "b"}}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			ctx := Ctx{RequestCtx: &fasthttp.RequestCtx{}}
			result := success(tc.data)
			b.ReportAllocs()
			for b.Loop() {
				ctx.RequestCtx.Response.Reset()
				ctx.send(result)
			}
		})
	}
}

func BenchmarkRouteDispatch(b *testing.B) {
	for _, n := range []int{1, 16, 64, 512} {
		f := newFun()
		h := func(c *RouteCtx) error { return nil }
		if err := f.BindRoute("GET", "/exact", h); err != nil {
			b.Fatal(err)
		}
		for i := range n {
			if err := f.BindRoute("GET", fmt.Sprintf("/route%d/*", i), h); err != nil {
				b.Fatal(err)
			}
		}
		for _, tc := range []struct{ name, path string }{
			{"Exact", "/exact"}, {"First", "/route0/file"}, {"Last", fmt.Sprintf("/route%d/file", n-1)}, {"Miss", "/not-registered"},
		} {
			b.Run(fmt.Sprintf("%d/%s", n, tc.name), func(b *testing.B) {
				ctx := &fasthttp.RequestCtx{}
				ctx.Request.Header.SetMethod(fasthttp.MethodGet)
				ctx.Request.Header.Set("X-Forwarded-For", "198.51.100.1, 192.168.0.1")
				ctx.Request.SetRequestURI(tc.path)
				b.ReportAllocs()
				for b.Loop() {
					ctx.Response.Reset()
					f.handle(ctx)
				}
			})
		}
	}
}

func BenchmarkNDJSONEncoding(b *testing.B) {
	for _, tc := range []struct {
		name string
		data any
	}{
		{"Scalar", "hello"},
		{"Object", BenchRPCDto{Id: 9007199254740993, Tags: []string{"a", "b"}}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			w := bufio.NewWriter(io.Discard)
			b.ReportAllocs()
			for b.Loop() {
				if err := writeNDJSON(w, tc.data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkRPCOverTCP measures concurrent keep-alive calls over loopback.
func BenchmarkRPCOverTCP(b *testing.B) {
	f := newFun()
	if err := f.BindService(&BenchRPCSvc{}); err != nil {
		b.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	srv := f.newServer()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	tr := &http.Transport{MaxIdleConnsPerHost: 128}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	b.Cleanup(func() {
		tr.CloseIdleConnections()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.ShutdownWithContext(ctx); err != nil {
			b.Error(err)
		}
		_ = ln.Close()
		if err := <-done; err != nil {
			b.Error(err)
		}
	})
	url := "http://" + ln.Addr().String() + "/cell"
	const payload = `{"serviceName":"BenchRPCSvc","methodName":"Ping"}`
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			resp, err := client.Post(url, "application/json", strings.NewReader(payload))
			if err != nil {
				b.Error(err)
				return
			}
			_, err = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK {
				b.Errorf("response status %d, read error %v", resp.StatusCode, err)
				return
			}
		}
	})
}

func BenchmarkFileLogging(b *testing.B) {
	start := currentLogger()
	b.Cleanup(func() { ConfigLogger(start) })
	ConfigLoggerWithFileReuse(Logger{Mode: FileMode, LogFilePath: b.TempDir(), MaxSizeFile: 64})
	writeLog("warm up")
	b.ReportAllocs()
	for b.Loop() {
		writeLog("[2026-12-07 12:00:00] [INFO] performance benchmark message")
	}
}
