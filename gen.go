package fun

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"text/template"
)

type Gen interface {
	typeToTemplateType(t reflect.Type) string
	genService(svc *genSvc, serviceContext *genServiceType)
	genDefaultService()
	genStruct(t reflect.Type) *genImportType
	getEnum(t reflect.Type) *genImportType
	getName() string
}

// genSvc 生成器视图下的服务
type genSvc struct {
	name    string
	methods []*genMethod
}

// genMethod 生成器视图下的方法
type genMethod struct {
	name     string
	sig      reflect.Type // 方法签名类型，Out(0) 为第一个返回值类型
	dtoType  reflect.Type
	isStream bool
}

// serviceGroups 按服务名和方法名稳定分组已注册方法
func (f *Fun) serviceGroups() []*genSvc {
	groups := map[string][]*genMethod{}
	for key, m := range f.methods {
		parts := strings.SplitN(key, ".", 2)
		svc, name := parts[0], parts[1]
		sig := m.function.Type()
		groups[svc] = append(groups[svc], &genMethod{
			name:     name,
			sig:      sig,
			dtoType:  m.dtoType,
			isStream: m.isStream,
		})
	}

	services := make([]*genSvc, 0, len(groups))
	for name, methods := range groups {
		sort.Slice(methods, func(i, j int) bool { return methods[i].name < methods[j].name })
		services = append(services, &genSvc{name: name, methods: methods})
	}
	sort.Slice(services, func(i, j int) bool { return services[i].name < services[j].name })
	return services
}

type genType struct {
	GenServiceList []*genServiceType
}

type genMethodType struct {
	MethodName      string
	ReturnValueText string
	DtoText         string
	// DtoFactoryText 是去掉 "dto:" 参数名前缀的裸类型文本，供流方法的
	// dto | (() => dto) 工厂联合类型使用（DtoText 自带参数名不能直接复用）
	DtoFactoryText  string
	ArgsText        string
	GenericTypeText string
	IsProxy         bool
	IsStream        bool
}

type genEnumType struct {
	Names        []string
	DisplayNames []string
	Name         string
}

type genImportType struct {
	Name string
}

type genServiceType struct {
	ServiceName       string
	GenMethodTypeList []*genMethodType
	GenImport         []*genImportType
	IsIncludeProxy    bool
	IsIncludeRequest  bool
	IsIncludeStream   bool
}

type genClassType struct {
	Name              string
	GenImport         []*genImportType
	GenClassFieldType []*genClassFieldType
}

type genClassFieldType struct {
	Name string
	Type string
	Tag  string
}

func deduplicateServiceImports(imports []*genImportType) []*genImportType {
	seen := make(map[string]bool)
	var result []*genImportType
	for _, imp := range imports {
		if !seen[imp.Name] {
			seen[imp.Name] = true
			result = append(result, imp)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func parseGenericTypeParams(typeName string) string {
	start := strings.Index(typeName, "[")
	end := strings.LastIndex(typeName, "]")
	paramsStr := typeName[start+1 : end]
	params := strings.Split(paramsStr, ",")
	for i, param := range params {
		LL := strings.Split(strings.TrimSpace(param), ".")
		params[i] = firstLetterToUpper(LL[len(LL)-1])
	}
	return strings.Join(params, "")
}

func getGenericTypeName(typeName string) string {
	start := strings.Index(typeName, "[")
	return typeName[0:start]
}

// genRun 只在单次、单语言生成内复用状态，不影响下次生成的目录和注册表。
type genRun struct {
	dir, language string
	types         map[reflect.Type]*genImportType
	templates     map[string]*template.Template
	buf           bytes.Buffer
}

func newGenRun(language string) *genRun {
	dir := filepath.Join(getDirectory(), language)
	if err := os.MkdirAll(dir, 0755); err != nil {
		panic(err.Error())
	}
	return &genRun{
		dir: dir, language: language,
		types: make(map[reflect.Type]*genImportType), templates: make(map[string]*template.Template),
	}
}

func (r *genRun) write(templateContent string, name string, data any) {
	tmpl := r.templates[templateContent]
	if tmpl == nil {
		tmpl = template.Must(template.New(r.language).Parse(templateContent))
		r.templates[templateContent] = tmpl
	}
	r.buf.Reset()
	if err := tmpl.Execute(&r.buf, data); err != nil {
		panic(err.Error())
	}
	if err := os.WriteFile(filepath.Join(r.dir, name+"."+r.language), r.buf.Bytes(), 0644); err != nil {
		panic(err.Error())
	}
}

func genLeafType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Ptr || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	return t
}

// GenCode 执行代码生成：清空输出目录后按顺序运行每个生成器
func GenCode(genList ...Gen) {
	if err := os.RemoveAll(getDirectory()); err != nil && !os.IsNotExist(err) {
		panic(err.Error())
	}
	for _, gen := range genList {
		gen.genDefaultService()
	}
}

var directory = "./gen"

func SetOutput(path string) {
	directory = path
}

func getDirectory() string {
	return directory
}

var camelToSnakePattern = regexp.MustCompile(`([a-z0-9])([A-Z])`)

func camelToSnake(s string) string {
	snake := camelToSnakePattern.ReplaceAllString(s, `${1}_${2}`)
	return strings.ToLower(snake)
}
