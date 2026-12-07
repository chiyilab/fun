package fun

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"unicode"
)

func isPrivate(value string) bool {
	if value == "" {
		return false // 匿名类型名：交由各处的具名校验给出明确报错，不在此越界 panic
	}
	return !unicode.IsUpper([]rune(value)[0])
}

// checkType 注册期递归校验类型是否受支持：
// int/uint/string/bool/struct/slice/enum；不支持匿名结构体、私有类型、空结构体；
// 枚举要求 Names/DisplayNames 长度一致
func checkType(t reflect.Type) {
	checkTypeGraph(t, make(map[reflect.Type]bool))
}

func checkTypeGraph(t reflect.Type, seen map[reflect.Type]bool) {
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if seen[t] {
		// 具名结构体可引用自己；纯切片/指针环没有可生成的叶子类型。
		if t.Kind() == reflect.Slice {
			for elem := t.Elem(); elem.Kind() == reflect.Slice || elem.Kind() == reflect.Ptr; elem = elem.Elem() {
				if elem == t {
					panic(fmt.Sprintf("fun: unsupported recursive slice type %s", t))
				}
			}
		}
		return
	}
	seen[t] = true
	if strings.Contains(t.String(), "{}") {
		panic(fmt.Sprintf("fun: %s generic types containing 'any' or interface{} are not supported", t.Name()))
	}
	switch t.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.String, reflect.Bool:
		if t.Kind() == reflect.Uint8 && (t.Implements(displayEnumType) || t.Implements(enumType)) && isPrivate(t.Name()) {
			panic("fun:" + t.Name() + " cannot be Private")
		}
		if t.Kind() == reflect.Uint8 && t.Implements(displayEnumType) {
			enumValue := reflect.New(t).Elem().Interface().(displayEnum)
			if len(enumValue.DisplayNames()) != len(enumValue.Names()) {
				panic("fun: " + t.Name() + " enum names and display names must be the same length")
			}
		}
	case reflect.Struct:
		if t.Name() == "" {
			panic("fun: anonymous struct types are not supported, define a named type")
		}
		if t.NumField() == 0 {
			panic("fun: " + t.Name() + " must have at least one field")
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if isPrivate(f.Name) {
				panic("fun:" + f.Name + " cannot be Private")
			}
			checkTypeGraph(f.Type, seen)
		}
	case reflect.Slice:
		checkTypeGraph(t.Elem(), seen)
	default:
		name := t.Name()
		if name == "" {
			name = t.String() // 匿名/内建组合类型（如 interface{}）给出可读的名字
		}
		panic("fun:Unsupported types " + name)
	}
}

// dtoCheck 是注册期构建的只读校验计划。先登记节点再展开，以支持递归 DTO。
type dtoCheck struct {
	kind     reflect.Kind
	typ      reflect.Type
	enum     bool
	fields   []dtoField
	element  *dtoCheck
	nullable bool // 仅用于切片元素
	elemName string
}

type dtoField struct {
	name, key string
	required  bool
	check     *dtoCheck
}

func buildDTOCheck(t reflect.Type, plans map[reflect.Type]*dtoCheck) *dtoCheck {
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if plan := plans[t]; plan != nil {
		return plan
	}
	p := &dtoCheck{kind: t.Kind(), typ: t}
	plans[t] = p
	switch p.kind {
	case reflect.Struct:
		p.fields = make([]dtoField, t.NumField())
		for i := range p.fields {
			f := t.Field(i)
			kind := f.Type.Kind()
			p.fields[i] = dtoField{f.Name, firstLetterToLower(f.Name), kind != reflect.Ptr && kind != reflect.Slice, buildDTOCheck(f.Type, plans)}
		}
	case reflect.Slice:
		elem := t.Elem()
		p.nullable = elem.Kind() == reflect.Ptr
		p.element = buildDTOCheck(elem, plans)
		p.elemName = elem.Name()
	case reflect.Uint8:
		p.enum = t.Implements(enumType) || t.Implements(displayEnumType)
	}
	return p
}

func (p *dtoCheck) validate(value any, method string) error {
	switch p.kind {
	case reflect.Struct:
		obj, ok := value.(map[string]any)
		if !ok {
			return callError(fmt.Errorf("fun: method %s DTO %s must be an object", method, p.typ.Name()))
		}
		for _, field := range p.fields {
			v, ok := obj[field.key]
			if !ok && field.key != field.name {
				v = obj[field.name]
			}
			if v == nil {
				if field.required {
					return callError(fmt.Errorf("fun: %s Dto must be a pointer or have a corresponding field in the map", field.name))
				}
				continue
			}
			if err := field.check.validateValue(v, method, field.name); err != nil {
				return err
			}
		}
	case reflect.Slice:
		list, ok := value.([]any)
		if !ok {
			return callError(errors.New("fun: Dto must be an array"))
		}
		for _, v := range list {
			if v == nil {
				if !p.nullable {
					return callError(fmt.Errorf("fun:%s Dto must be a pointer or have a corresponding field in the map", p.elemName))
				}
				continue
			}
			if err := p.element.validateValue(v, method, p.element.typ.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *dtoCheck) validateValue(v any, method, name string) error {
	if p.enum {
		return checkEnumValue(p.typ, v, name)
	}
	if p.kind == reflect.Struct || p.kind == reflect.Slice {
		return p.validate(v, method)
	}
	return nil
}

// 在原始数值上判范围，避免 256 等值先截断为合法的 uint8。
func checkEnumValue(t reflect.Type, value any, name string) error {
	limit := min(len(reflect.Zero(t).Interface().(enum).Names()), 256)
	var valid bool
	switch v := value.(type) {
	case float64:
		valid = v >= 0 && v < float64(limit) && v == math.Trunc(v)
	case float32:
		f := float64(v)
		valid = f >= 0 && f < float64(limit) && f == math.Trunc(f)
	case uint8:
		valid = int(v) < limit
	case uint16:
		valid = v < uint16(limit)
	case uint32:
		valid = v < uint32(limit)
	case uint64:
		valid = v < uint64(limit)
	case int:
		valid = v >= 0 && v < limit
	case int8:
		valid = v >= 0 && int(v) < limit
	case int16:
		valid = v >= 0 && int(v) < limit
	case int32:
		valid = v >= 0 && v < int32(limit)
	case int64:
		valid = v >= 0 && v < int64(limit)
	default:
		return callError(errors.New("Fun:" + name + " Dto enum value type is not supported"))
	}
	if !valid {
		return callError(errors.New("Fun:" + name + " Dto value out of range"))
	}
	return nil
}
