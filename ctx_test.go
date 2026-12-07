package fun

import "testing"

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
