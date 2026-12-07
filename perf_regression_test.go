package fun

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/valyala/fasthttp"
)

func TestIndexedWildcardOrder(t *testing.T) {
	for _, n := range []int{4, wildcardIndexThreshold + 4} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := newFun()
			for i, path := range []string{"/root/*", "/root/deeper/*", "/root/deeper/exact"} {
				if err := f.BindRoute("GET", path, func(c *RouteCtx) error {
					_, err := fmt.Fprintf(c.RequestCtx, "%d:%s", i, c.Wildcard)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			for i := range n {
				if err := f.BindRoute("GET", fmt.Sprintf("/unused%d/*", i), func(*RouteCtx) error { return nil }); err != nil {
					t.Fatal(err)
				}
			}
			for path, want := range map[string]string{
				"/root": "0:/root", "/root/deeper/": "0:deeper/",
				"/root/deeper/exact": "2:", "/rooted/test": "",
			} {
				ctx := new(fasthttp.RequestCtx)
				ctx.Request.Header.SetMethod(fasthttp.MethodGet)
				ctx.Request.SetRequestURI(path)
				f.handle(ctx)
				if got := string(ctx.Response.Body()); got != want || (want == "" && ctx.Response.StatusCode() != fasthttp.StatusNotFound) {
					t.Errorf("%s: got %q (status %d), want %q", path, got, ctx.Response.StatusCode(), want)
				}
			}
		})
	}
}

type FullRangeEnum uint8

func (FullRangeEnum) Names() []string { return fullRangeEnumNames[:] }

var fullRangeEnumNames [256]string

func TestDTOPlanPreservesNullAndEnumBounds(t *testing.T) {
	typ := reflect.TypeFor[FullRangeEnum]()
	if err := checkEnumValue(typ, float64(255), "Value"); err != nil {
		t.Fatal(err)
	}
	if err := checkEnumValue(typ, uint16(256), "Value"); err == nil {
		t.Fatal("enum accepted 256")
	}
	plan := buildDTOCheck(reflect.TypeFor[GenPointerFieldItem](), make(map[reflect.Type]*dtoCheck))
	if err := plan.validate(map[string]any{"Name": "x", "children": []any{nil, map[string]any{"name": "child"}}}, "Test"); err != nil {
		t.Fatal(err)
	}
	if err := plan.validate(map[string]any{"Name": "fallback", "name": nil}, "Test"); err == nil {
		t.Fatal("explicit null must not fall back to the Go field name")
	}
}

type perfCustomJSON struct{}

func (perfCustomJSON) MarshalJSON() ([]byte, error) {
	return []byte(`{"Name":"x","name":9007199254740993}`), nil
}

func TestOptimizedNDJSONWireOutput(t *testing.T) {
	var output bytes.Buffer
	w := bufio.NewWriter(&output)
	for _, tc := range []struct {
		value any
		line  string
	}{
		{"<&>\t", `"<&>\t"`},
		{int64(9007199254740993), `9007199254740993`},
		{perfCustomJSON{}, `{"name":"x","name":9007199254740993}`},
		{[]*GenPointerFieldItem{nil, nil}, `[null,null]`},
	} {
		output.Reset()
		if err := writeNDJSON(w, tc.value); err != nil {
			t.Fatal(err)
		}
		if got := output.String(); got != tc.line+"\n" {
			t.Errorf("wire output = %q, want %q", got, tc.line+"\n")
		}
	}
}

func TestFileLogReuseAndRotation(t *testing.T) {
	dir := t.TempDir()
	cfg := Logger{Mode: FileMode, LogFilePath: dir, MaxSizeFile: 1, MaxNumberFiles: 2}
	var sink fileLogSink
	defer sink.reset()
	day := time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local)
	keep := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	sink.write(cfg, true, day, "a")
	first := sink.file
	sink.write(cfg, true, day, strings.Repeat("b", (1<<20)-3))
	if first == nil || sink.file != first || sink.size != 1<<20 {
		t.Fatal("should reuse the file and count the newline at the size limit")
	}
	sink.write(cfg, true, day, "next")
	if sink.file == nil || filepath.Base(sink.file.Name()) != "2026-01-02.log.2" {
		t.Fatal("size rotation did not open the next file")
	}
	sink.write(cfg, true, day.AddDate(0, 0, 1), "next day")
	if sink.file == nil || filepath.Base(sink.file.Name()) != "2026-01-03.log.1" {
		t.Fatal("date rotation did not open the next file")
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-01-02.log.1")); !os.IsNotExist(err) {
		t.Fatalf("oldest file should be trimmed, got %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}
}

func TestFileLogReconfigureClosesHandle(t *testing.T) {
	start := currentLogger()
	t.Cleanup(func() { ConfigLogger(start) })
	first, second := t.TempDir(), t.TempDir()
	ConfigLoggerWithFileReuse(Logger{Mode: FileMode, LogFilePath: first})
	writeLog("before")
	logMutex.Lock()
	old := fileSink.file
	logMutex.Unlock()
	if old == nil {
		t.Fatal("missing retained file")
	}
	ConfigLogger(Logger{Mode: FileMode, LogFilePath: second})
	if _, err := old.Stat(); err == nil {
		t.Fatal("old file left open after reconfigure")
	}
	writeLog("after")
	paths, err := filepath.Glob(filepath.Join(second, "*.log.*"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("new log file: %v, %v", paths, err)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil || !strings.Contains(string(data), "after\n") {
		t.Fatalf("new log content: %q, %v", data, err)
	}
}
