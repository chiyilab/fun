package fun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type GenPointerFieldItem struct {
	Name     string
	Children []*GenPointerFieldItem
}
type GenPointerReturnItem struct{ Name string }
type GenPointerStreamItem struct{ Name string }

type GenPointerSliceDto struct {
	Items  []*GenPointerFieldItem
	Groups [][]*GenPointerFieldItem
}

type GenPointerSliceSvc struct{}

func (*GenPointerSliceSvc) Echo(dto GenPointerSliceDto) (GenPointerSliceDto, error) {
	return dto, nil
}

func (*GenPointerSliceSvc) List() ([][]*GenPointerReturnItem, error) { return nil, nil }

func (*GenPointerSliceSvc) Watch() (*Stream[[][]*GenPointerStreamItem], error) { return nil, nil }

func TestGeneratedPointerSliceTypes(t *testing.T) {
	isolateGeneratorGlobals(t)
	f := GetFun()
	if err := f.BindService(&GenPointerSliceSvc{}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	out := filepath.Join(root, "gen")
	SetOutput(out)
	GenCode(GenGo{}, GenTs{})
	files := generatedFiles(t, out)
	for name, want := range map[string][]string{
		"ts/genPointerSliceDto.ts": {`import type genPointerFieldItem`, `items:(genPointerFieldItem | null)[]`, `groups:(genPointerFieldItem | null)[][]`},
		"ts/genPointerSliceSvc.ts": {`import type genPointerReturnItem`, `import type genPointerStreamItem`, `result<(genPointerReturnItem | null)[][]>`, `stream<(genPointerStreamItem | null)[][]>`},
	} {
		for _, fragment := range want {
			if !strings.Contains(files[name], fragment) {
				t.Errorf("%s missing %q", name, fragment)
			}
		}
	}
	if t.Failed() {
		return
	}

	url := serveFun(t, f)
	const test = `package api

import (
	"os"
	"testing"
)

func TestNullableSliceRoundTrip(t *testing.T) {
	api, err := CreateApi(os.Getenv("FUN_TEST_URL"))
	if err != nil { t.Fatal(err) }
	result := api.GenPointerSliceSvc.Echo(GenPointerSliceDto{
		Items: []*GenPointerFieldItem{nil, nil},
		Groups: [][]*GenPointerFieldItem{{nil, {Name: "test"}}},
	})
	if result.Status != 0 || result.Data == nil {
		t.Fatalf("unexpected result: %+v", result)
	}
	if got := result.Data.Items; len(got) != 2 || got[0] != nil || got[1] != nil {
		t.Fatalf("items = %+v, want two nil entries", got)
	}
	if got := result.Data.Groups; len(got) != 1 || len(got[0]) != 2 || got[0][0] != nil || got[0][1] == nil || got[0][1].Name != "test" {
		t.Fatalf("groups = %+v, want one nil and one value", got)
	}
}
`
	t.Run("Go", func(t *testing.T) {
		for name, body := range map[string]string{
			"go.mod":                       "module testclient\n\ngo 1.27\n",
			"gen/go/pointer_slice_test.go": test,
		} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", "test", "-count=1", "./gen/go")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOWORK=off", "FUN_TEST_URL="+url)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generated Go tests: %v\n%s", err, output)
		}
	})
	t.Run("TypeScript", func(t *testing.T) {
		tsc, err := exec.LookPath("tsc")
		if err != nil {
			t.Skip("tsc is not installed")
		}
		paths, err := filepath.Glob(filepath.Join(out, "ts", "*.ts"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("generated TypeScript paths: %v, %v", paths, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		args := append([]string{"--strict", "--noEmit", "--target", "ES2022", "--module", "ESNext", "--moduleResolution", "bundler"}, paths...)
		if output, err := exec.CommandContext(ctx, tsc, args...).CombinedOutput(); err != nil {
			t.Fatalf("generated TypeScript checks: %v\n%s", err, output)
		}
	})
}
