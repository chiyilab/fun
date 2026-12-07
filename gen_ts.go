package fun

import (
	"reflect"
	"strings"
)

type GenTs struct {
	template templateTs
	run      *genRun
}

func (ctx GenTs) typeToTemplateType(t reflect.Type) string {
	text := ""
	if t.Kind() == reflect.Ptr {
		text += " | null"
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if t.Kind() == reflect.Uint8 && (t.Implements(displayEnumType) || t.Implements(enumType)) {
			text = firstLetterToLower(t.Name()) + text
		} else {
			text = "number" + text
		}
	case reflect.Bool:
		text = "boolean" + text
	case reflect.String, reflect.Struct:
		text = firstLetterToLower(t.Name()) + text
	default:
		element := ctx.typeToTemplateType(t.Elem())
		if t.Elem().Kind() == reflect.Ptr {
			element = "(" + element + ")"
		}
		text = element + "[]" + text
	}
	return text
}

func (ctx GenTs) genService(svc *genSvc, serviceContext *genServiceType) {
	var nestedImports []*genImportType

	for _, gm := range svc.methods {
		var returnValueText string
		var dtoText string
		var argsText string
		var genericTypeText string

		// () error：无数据返回，客户端类型为 void
		if gm.sig.NumOut() == 1 && gm.sig.Out(0) == errorType {
			genericTypeText = "void"
			returnValueText = "result<void>"
			if gm.dtoType != nil {
				v := firstLetterToLower(ctx.typeToTemplateType(gm.dtoType))
				if !strings.Contains(v, "[]") && strings.Contains(v, "[") {
					dtoText += "dto:" + getGenericTypeName(v) + parseGenericTypeParams(v)
				} else {
					dtoText += "dto:" + v
				}
				argsText += ",dto"
				nestedImports = append(nestedImports, ctx.genStruct(gm.dtoType))
			}
			serviceContext.IsIncludeRequest = true
			serviceContext.GenMethodTypeList = append(serviceContext.GenMethodTypeList, &genMethodType{
				MethodName:      firstLetterToLower(gm.name),
				ReturnValueText: returnValueText,
				DtoText:         dtoText,
				DtoFactoryText:  strings.TrimPrefix(dtoText, "dto:"),
				ArgsText:        argsText,
				GenericTypeText: genericTypeText,
			})
			continue
		}

		returnType := gm.sig.Out(0)
		if gm.isStream {
			serviceContext.IsIncludeStream = true
			returnValueText = "void"
			if msgT := streamMsgType(returnType); msgT != nil && msgT.Kind() != reflect.Interface {
				t := firstLetterToLower(ctx.typeToTemplateType(msgT))
				if !strings.Contains(t, "[]") && strings.Contains(t, "[") {
					genericTypeText = getGenericTypeName(t) + parseGenericTypeParams(t)
				} else {
					genericTypeText = t
				}
				nestedImports = ctx.genReturnTypes(msgT, nestedImports)
			} else {
				// Stream[any]：消息类型由运行期决定，客户端回调给 any
				genericTypeText = "any"
			}
		} else {
			serviceContext.IsIncludeRequest = true
			t := firstLetterToLower(ctx.typeToTemplateType(returnType))
			if !strings.Contains(t, "[]") && strings.Contains(t, "[") {
				returnValueText = getGenericTypeName(t) + parseGenericTypeParams(t)
			} else {
				returnValueText = t
			}
			genericTypeText = returnValueText
			nestedImports = ctx.genReturnTypes(returnType, nestedImports)
			returnValueText = "result<" + returnValueText + ">"
		}

		if gm.dtoType != nil {
			v := firstLetterToLower(ctx.typeToTemplateType(gm.dtoType))
			if !strings.Contains(v, "[]") && strings.Contains(v, "[") {
				dtoText += "dto:" + getGenericTypeName(v) + parseGenericTypeParams(v)
			} else {
				dtoText += "dto:" + v
			}
			argsText += ",dto"
			nestedImports = append(nestedImports, ctx.genStruct(gm.dtoType))
		}

		serviceContext.GenMethodTypeList = append(serviceContext.GenMethodTypeList, &genMethodType{
			MethodName:      firstLetterToLower(gm.name),
			ReturnValueText: returnValueText,
			DtoText:         dtoText,
			DtoFactoryText:  strings.TrimPrefix(dtoText, "dto:"),
			ArgsText:        argsText,
			GenericTypeText: firstLetterToLower(genericTypeText),
			IsStream:        gm.isStream,
		})
	}
	serviceContext.GenImport = deduplicateServiceImports(nestedImports)

	ctx.run.write(ctx.template.genServiceTemplate(), firstLetterToLower(svc.name), serviceContext)
}

// genReturnTypes 递归生成返回类型涉及的 struct/enum 导入
func (ctx GenTs) genReturnTypes(returnType reflect.Type, nestedImports []*genImportType) []*genImportType {
	returnType = genLeafType(returnType)
	if returnType.Kind() == reflect.Struct {
		nestedImports = append(nestedImports, ctx.genStruct(returnType))
	}
	if returnType.Kind() == reflect.Uint8 && (returnType.Implements(displayEnumType) || returnType.Implements(enumType)) {
		nestedImports = append(nestedImports, ctx.getEnum(returnType))
	}
	return nestedImports
}

func (ctx GenTs) genDefaultService() {
	ctx.run = newGenRun(ctx.getName())
	f := GetFun()
	genContext := genType{GenServiceList: []*genServiceType{}}

	for _, svc := range f.serviceGroups() {
		serviceContext := &genServiceType{
			ServiceName:       firstLetterToLower(svc.name),
			GenMethodTypeList: []*genMethodType{},
		}
		genContext.GenServiceList = append(genContext.GenServiceList, serviceContext)
		ctx.genService(svc, serviceContext)
	}
	ctx.run.write(ctx.template.genClientTemplate(), "client", nil)
	ctx.run.write(ctx.template.genDefaultServiceTemplate(), "fun", genContext)
}

func (ctx GenTs) genStruct(t reflect.Type) *genImportType {
	if known := ctx.run.types[t]; known != nil {
		return known
	}
	var structTemplate genClassType
	if !strings.Contains(t.String(), "[]") && strings.Contains(t.String(), "[") {
		structTemplate = genClassType{
			Name: firstLetterToLower(getGenericTypeName(t.Name())) + parseGenericTypeParams(t.Name()),
		}
	} else {
		structTemplate = genClassType{
			Name: firstLetterToLower(t.Name()),
		}
	}
	imp := &genImportType{Name: structTemplate.Name}
	ctx.run.types[t] = imp
	var nestedImports []*genImportType

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		fieldType := field.Type
		jsType := ctx.typeToTemplateType(fieldType)
		name := field.Name
		if fieldType.Kind() == reflect.Ptr {
			name += "?"
		}
		if !strings.Contains(jsType, "[]") && strings.Contains(jsType, "[") {
			structTemplate.GenClassFieldType = append(structTemplate.GenClassFieldType, &genClassFieldType{
				Name: firstLetterToLower(name),
				Type: firstLetterToLower(getGenericTypeName(jsType)) + parseGenericTypeParams(jsType),
			})
		} else {
			structTemplate.GenClassFieldType = append(structTemplate.GenClassFieldType, &genClassFieldType{
				Name: firstLetterToLower(name),
				Type: firstLetterToLower(jsType),
			})
		}

		if genLeafType(fieldType) != t {
			nestedImports = ctx.genReturnTypes(fieldType, nestedImports)
		}
	}

	structTemplate.GenImport = deduplicateServiceImports(nestedImports)
	ctx.run.write(ctx.template.genStructTemplate(), structTemplate.Name, structTemplate)
	return imp
}

func (ctx GenTs) getEnum(t reflect.Type) *genImportType {
	if known := ctx.run.types[t]; known != nil {
		return known
	}
	var enumTemplate genEnumType
	statusValue := reflect.New(t).Elem()
	if t.Implements(displayEnumType) {
		enumValue := statusValue.Interface().(displayEnum)
		enumTemplate.Names = enumValue.Names()
		enumTemplate.DisplayNames = enumValue.DisplayNames()
	} else {
		enumValue := statusValue.Interface().(enum)
		enumTemplate.Names = enumValue.Names()
	}
	enumTemplate.Name = firstLetterToLower(t.Name())

	ctx.run.write(ctx.template.genEnumTemplate(), enumTemplate.Name, enumTemplate)
	imp := &genImportType{Name: enumTemplate.Name}
	ctx.run.types[t] = imp
	return imp
}

func (ctx GenTs) getName() string {
	return "ts"
}
