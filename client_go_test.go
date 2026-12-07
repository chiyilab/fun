package fun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// 编译并运行真实生成的客户端，验证它和服务端使用同一套建流协议。
func TestGeneratedGoStreamProtocol(t *testing.T) {
	isolateGeneratorGlobals(t)
	f := GetFun()
	if err := f.BindService(&ProtocolStreamSvc{}); err != nil {
		t.Fatal(err)
	}
	url := serveFun(t, f)
	root := t.TempDir()
	SetOutput(filepath.Join(root, "gen"))
	GenCode(GenGo{})
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module testclient\n\ngo 1.27\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const test = `package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGeneratedClient(t *testing.T) {
	api, err := CreateApi(os.Getenv("FUN_TEST_URL"))
	if err != nil {
		t.Fatal(err)
	}
	api.SetHttpClient(&http.Client{Timeout: 5 * time.Second})
	var received []Result[any]
	api.AddResponseInterceptor(func(_, _ string, r Result[any]) error {
		received = append(received, r)
		return nil
	})

	for _, tc := range []struct {
		method func() (<-chan any, error)
		status uint8
		code   uint16
		msg    string
	}{
		{api.ProtocolStreamSvc.Before, 1, 0, "before stream"},
		{api.ProtocolStreamSvc.Business, 2, 4201, "business before stream"},
	} {
		received = nil
		ch, err := tc.method()
		var result Result[any]
		if ch != nil || !errors.As(err, &result) {
			t.Fatalf("want Result error and no stream, got channel %v, error %v", ch, err)
		}
		if result.Status != tc.status || result.Error() != tc.msg ||
			(tc.code != 0 && (result.Code == nil || *result.Code != tc.code)) {
			t.Fatalf("unexpected result %+v", result)
		}
		if len(received) != 1 || received[0].Status != result.Status || received[0].Error() != result.Error() {
			t.Fatalf("interceptor did not receive the real result: %+v", received)
		}
	}

	received = nil
	ch, err := api.ProtocolStreamSvc.Empty()
	if err != nil || ch == nil {
		t.Fatalf("want an empty stream, got channel %v, error %v", ch, err)
	}
	if msg, ok := <-ch; ok {
		t.Fatalf("empty stream returned %v", msg)
	}
	if len(received) != 1 || received[0].Status != 0 {
		t.Fatalf("empty stream should report success: %+v", received)
	}
	if r := api.ProtocolStreamSvc.Ping(); r.Status != 0 || r.Data == nil || *r.Data != "ok" {
		t.Fatalf("unexpected ordinary result: %+v", r)
	}

	rejected := errors.New("interceptor rejected")
	api.AddResponseInterceptor(func(_, _ string, _ Result[any]) error { return rejected })
	if ch, err := api.ProtocolStreamSvc.Business(); ch != nil || !errors.Is(err, rejected) {
		t.Fatalf("want interceptor error and no stream, got channel %v, error %v", ch, err)
	}
}

type streamTransport func(*http.Request) (*http.Response, error)

func (f streamTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type streamTestBody struct {
	io.Reader
	closed chan struct{}
}

func (b streamTestBody) Close() error { close(b.closed); return nil }

type streamTestReader func([]byte) (int, error)

func (f streamTestReader) Read(p []byte) (int, error) { return f(p) }

func TestStreamWithContext(t *testing.T) {
	for _, tc := range []struct{ name, payload, want string }{
		{"EOF", "\"ok\"\n", ""},
		{"bad frame", "not-json\n", "decode NDJSON"},
		{"oversized frame", strings.Repeat("x", 128 << 10), "token too long"},
		{"read error", "", "interrupted transport"},
		{"canceled sending", "\"ok\"\n", "context canceled"},
		{"canceled reading", "", "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			closed, reading := make(chan struct{}), make(chan struct{})
			c, _ := NewClient("http://example.invalid")
			c.SetHttpClient(&http.Client{Transport: streamTransport(func(req *http.Request) (*http.Response, error) {
				var reader io.Reader = strings.NewReader(tc.payload)
				switch tc.name {
				case "read error":
					reader = streamTestReader(func([]byte) (int, error) { return 0, errors.New(tc.want) })
				case "canceled sending", "canceled reading":
					reader = streamTestReader(func(p []byte) (int, error) {
						close(reading)
						if tc.name == "canceled sending" {
							return copy(p, tc.payload), nil
						}
						<-req.Context().Done()
						return 0, req.Context().Err()
					})
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/x-ndjson"}}, Body: streamTestBody{reader, closed}}, nil
			})})
			messages, errs, err := StreamWithContext[string](ctx, c, "Svc", "Stream")
			if err != nil { t.Fatal(err) }
			if strings.HasPrefix(tc.name, "canceled") {
				select {
				case <-reading:
				case <-time.After(time.Second): t.Fatal("reader did not start")
				}
				cancel() // Deliberately leave the message channel unread.
			} else {
				for range messages {}
			}
			select {
			case err := <-errs:
				if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Fatalf("terminal error = %v, want %q", err, tc.want)
				}
				if strings.HasPrefix(tc.name, "canceled") && !errors.Is(err, context.Canceled) {
					t.Fatalf("terminal error = %v, want context.Canceled", err)
				}
			case <-time.After(time.Second): t.Fatal("stream did not finish")
			}
			if _, ok := <-errs; ok { t.Fatal("expected closed error channel") }
			if _, ok := <-messages; ok { t.Fatal("expected closed message channel") }
			select {
			case <-closed:
			default: t.Fatal("body was not closed")
			}
		})
	}
}

func TestMediaType(t *testing.T) {
	for _, tc := range []struct{ contentType, body string }{
		{"application/x-ndjson; charset=utf-8", "\n\"message\"\n"},
		{"application/json", "{\"status\":0}"},
		{"application/json", "{}"},
		{"text/html", "<html>unexpected</html>"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", tc.contentType)
			_, _ = w.Write([]byte(tc.body))
		}))
		c, _ := NewClient(srv.URL)
		c.SetHttpClient(srv.Client())
		ch, err := Stream[string](c, "Svc", "Stream")
		if tc.contentType == "application/x-ndjson; charset=utf-8" {
			if err != nil || ch == nil {
				t.Fatalf("want stream, got channel %v, error %v", ch, err)
			}
			if msg := <-ch; msg != "message" {
				t.Fatalf("unexpected message %q", msg)
			}
			if _, ok := <-ch; ok {
				t.Fatal("expected end of stream")
			}
		} else if err == nil || ch != nil {
			t.Fatalf("want protocol error for %q, got channel %v, error %v", tc.body, ch, err)
		}
		srv.Close()
	}
}
`
	if err := os.WriteFile(filepath.Join(root, "gen", "go", "protocol_test.go"), []byte(test), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "-count=1", "./gen/go")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off", "FUN_TEST_URL="+url)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated Go tests: %v\n%s", err, output)
	}
}
