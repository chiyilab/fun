package fun

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"testing"

	"github.com/valyala/fasthttp"
)

func TestSendSuccessData(t *testing.T) {
	cases := []struct {
		name string
		data any
		want string // 空字符串表示字段应省略；JSON 空字符串的字面量是 `""`。
	}{
		{"no data", nil, ""},
		{"empty slice", []string{}, `[]`},
		{"nil slice", []string(nil), `[]`},
		{"nil slice pointer", (*[]string)(nil), `null`},
		{"pointer to empty slice", &[]string{}, `[]`},
		{"pointer to nonempty slice", &[]string{"foo"}, `["foo"]`},
		{"empty string", "", `""`},
		{"slice with nil entries", []*GenPointerFieldItem{nil, nil}, `[null,null]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := Ctx{RequestCtx: &fasthttp.RequestCtx{}}
			ctx.send(success(c.data))
			body := ctx.RequestCtx.Response.Body()
			var result map[string]jsontext.Value
			if err := json.Unmarshal(body, &result); err != nil {
				t.Fatalf("invalid response %q: %v", body, err)
			}
			if got, present := result["data"]; present != (c.want != "") || string(got) != c.want {
				t.Fatalf("response %s: data = %q (present: %t), want %q", body, got, present, c.want)
			}
		})
	}
}

func TestSendResultWithoutData(t *testing.T) {
	ctx := Ctx{RequestCtx: &fasthttp.RequestCtx{}}
	ctx.sendError(Error(4201, "业务失败\n请重试"))
	want := `{"code":4201,"msg":"业务失败\n请重试","status":2}`
	if got := string(ctx.RequestCtx.Response.Body()); got != want {
		t.Fatalf("response = %s, want %s", got, want)
	}
}

func TestLowerKeysFromJSON(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"nested", `{"Name":"x","Nested":{"InnerKey":1},"Arr":[{"DeepKey":2}]}`, `{"name":"x","nested":{"innerKey":1},"arr":[{"deepKey":2}]}`},
		{"int64 precision", `{"Big":9007199254740993}`, `{"big":9007199254740993}`},
		{"number literal kept", `{"N":1e3,"M":100.50}`, `{"n":1e3,"m":100.50}`},
		{"member order kept", `{"Z":1,"A":2}`, `{"z":1,"a":2}`},
		{"top array", `[{"Key":1},2,"Three"]`, `[{"key":1},2,"Three"]`},
		{"top scalar", `"JustString"`, `"JustString"`},
		{"empty object", `{}`, `{}`},
		{"string escapes kept", `{"K":"a\u0041"}`, `{"k":"aA"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := lowerKeysFromJSON([]byte(c.in))
			if err != nil {
				t.Fatalf("lowerKeysFromJSON: %v", err)
			}
			if string(got) != c.want {
				t.Fatalf("got %s want %s", got, c.want)
			}
		})
	}
}

func TestLowerKeysFromJSONInvalid(t *testing.T) {
	for _, in := range []string{`{"a":`, `not json`, `{"a":1} trailing`} {
		if _, err := lowerKeysFromJSON([]byte(in)); err == nil {
			t.Fatalf("expected error for %q", in)
		}
	}
}
