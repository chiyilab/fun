package fun

import (
	"path/filepath"
	"testing"
)

type BenchGenItem struct{ Name string }
type BenchGenDto struct{ Items []BenchGenItem }
type BenchGenSvc struct{}

func (*BenchGenSvc) Create(dto BenchGenDto) (BenchGenDto, error)  { return dto, nil }
func (*BenchGenSvc) Update(dto BenchGenDto) (BenchGenDto, error)  { return dto, nil }
func (*BenchGenSvc) Replace(dto BenchGenDto) (BenchGenDto, error) { return dto, nil }
func (*BenchGenSvc) List() ([]BenchGenItem, error)                { return nil, nil }

// BenchmarkGenCode 测量共享 DTO 的 Go/TS 生成，包括清理旧目录和写盘。
func BenchmarkGenCode(b *testing.B) {
	oldFun, oldDirectory := fun, directory
	b.Cleanup(func() { fun, directory = oldFun, oldDirectory })
	fun = newFun()
	fun.BindServiceForGen(&BenchGenSvc{})
	SetOutput(filepath.Join(b.TempDir(), "gen"))
	b.ReportAllocs()
	for b.Loop() {
		GenCode(GenGo{}, GenTs{})
	}
}
