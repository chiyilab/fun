package fun

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/valyala/fasthttp"
)

type ProtocolStreamSvc struct{}

func (*ProtocolStreamSvc) Ping() (string, error) { return "ok", nil }

func (*ProtocolStreamSvc) Empty() (*Stream[any], error) {
	stream := &Stream[any]{}
	go stream.Close()
	return stream, nil
}

func (*ProtocolStreamSvc) Before() (*Stream[any], error) {
	return nil, errors.New("before stream")
}

func (*ProtocolStreamSvc) Business() (*Stream[any], error) {
	return nil, Error(4201, "business before stream")
}

type failedStreamValue struct{}

func (failedStreamValue) MarshalJSON() ([]byte, error) { return nil, errors.New("encode failed") }

type StreamCleanupSvc struct{}

var streamCleanupObserved chan *Stream[any]

func newCleanupStream() *Stream[any] {
	st := &Stream[any]{}
	observed := streamCleanupObserved
	st.OnClose(func() {
		observed <- st
		panic("test OnClose panic") // must not mask the writer or setup error
	})
	return st
}

func (*StreamCleanupSvc) EncodeFailure() (*Stream[any], error) {
	st := newCleanupStream()
	go func() { _ = st.Send(failedStreamValue{}) }() // do not call Close
	return st, nil
}

func (*StreamCleanupSvc) SetupFailure() (*Stream[any], error) {
	return newCleanupStream(), Error(4201, "setup failed")
}

func TestServerStreamCleanupOnFailure(t *testing.T) {
	f := newFun()
	if err := f.BindService(&StreamCleanupSvc{}); err != nil {
		t.Fatal(err)
	}
	observed := make(chan *Stream[any], 1)
	streamCleanupObserved = observed
	url := serveFun(t, f)
	client := &http.Client{Timeout: 3 * time.Second}
	for _, method := range []string{"EncodeFailure", "SetupFailure"} {
		t.Run(method, func(t *testing.T) {
			resp, err := client.Post(url+"/cell", "application/json",
				strings.NewReader(`{"serviceName":"StreamCleanupSvc","methodName":"`+method+`"}`))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if method == "SetupFailure" && !strings.Contains(string(body), `"code":4201`) {
				t.Fatalf("original setup error was lost: %s", body)
			}
			select {
			case st := <-observed:
				if err := st.Send("after close"); err == nil {
					t.Fatal("Send succeeded after cleanup")
				}
				st.Close()
				select {
				case <-observed:
					t.Fatal("callback ran twice")
				default:
				}
			case <-time.After(time.Second):
				t.Fatal("OnClose did not run")
			}
		})
	}
}

func serveFun(t *testing.T, f *Fun) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- fasthttp.Serve(listener, f.handle) }()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return "http://" + listener.Addr().String()
}

func streamPost(t *testing.T, url, method string) (*http.Response, []byte) {
	t.Helper()
	body := strings.NewReader(`{"serviceName":"ProtocolStreamSvc","methodName":"` + method + `"}`)
	request, err := http.NewRequest(http.MethodPost, url+"/cell", body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Close = true
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, data
}

func TestServerStreamContentTypeAndEmptyStream(t *testing.T) {
	f := New()
	if err := f.BindService(&ProtocolStreamSvc{}); err != nil {
		t.Fatal(err)
	}
	response, body := streamPost(t, serveFun(t, f), "Empty")
	if got := response.Header.Get("Content-Type"); got != "application/x-ndjson" {
		t.Fatalf("Content-Type = %q", got)
	}
	if len(body) != 0 {
		t.Fatalf("empty stream returned %q", body)
	}
}

func TestServerStreamSetupErrorsUseResultProtocol(t *testing.T) {
	f := New()
	if err := f.BindService(&ProtocolStreamSvc{}); err != nil {
		t.Fatal(err)
	}
	url := serveFun(t, f)
	for _, test := range []struct {
		method string
		status uint8
		code   uint16
		msg    string
	}{
		{method: "Before", status: 1, msg: "before stream"},
		{method: "Business", status: 2, code: 4201, msg: "business before stream"},
	} {
		t.Run(test.method, func(t *testing.T) {
			response, body := streamPost(t, url, test.method)
			if strings.HasPrefix(response.Header.Get("Content-Type"), "application/x-ndjson") {
				t.Fatalf("setup error used stream Content-Type: %q", response.Header.Get("Content-Type"))
			}
			var result Result[any]
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("invalid Result body %q: %v", body, err)
			}
			if result.Status != test.status || result.Msg == nil || *result.Msg != test.msg {
				t.Fatalf("unexpected Result: %+v", result)
			}
			if test.code != 0 && (result.Code == nil || *result.Code != test.code) {
				t.Fatalf("code = %v, want %d", result.Code, test.code)
			}
		})
	}
}
