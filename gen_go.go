package fun

import (
	"reflect"
	"strings"
)

type GenGo struct {
	template templateGo
	run      *genRun
}

func (ctx GenGo) typeToTemplateType(t reflect.Type) string {
	text := ""
	if t.Kind() == reflect.Ptr {
		text += "*"
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Slice:
		text += "[]" + ctx.typeToTemplateType(t.Elem())
	default:
		text += t.Name()
	}
	return text
}

func (ctx GenGo) genService(svc *genSvc, serviceContext *genServiceType) {
	for _, gm := range svc.methods {
		var returnValueText string
		var dtoText string
		var argsText string
		var genericTypeText string

		// () error：无数据返回，客户端类型为 Void
		if gm.sig.NumOut() == 1 && gm.sig.Out(0) == errorType {
			genericTypeText = "Void"
			returnValueText = "Result[Void]"
			if gm.dtoType != nil {
				v := ctx.typeToTemplateType(gm.dtoType)
				if !strings.Contains(v, "[]") && strings.Contains(v, "[") {
					dtoText += "dto " + getGenericTypeName(v) + parseGenericTypeParams(v)
				} else {
					dtoText += "dto " + v
				}
				argsText += ",dto"
				ctx.genStruct(gm.dtoType)
			}
			serviceContext.GenMethodTypeList = append(serviceContext.GenMethodTypeList, &genMethodType{
				MethodName:      gm.name,
				ReturnValueText: returnValueText,
				DtoText:         dtoText,
				ArgsText:        argsText,
				GenericTypeText: genericTypeText,
			})
			continue
		}

		returnType := gm.sig.Out(0)
		if gm.isStream {
			serviceContext.IsIncludeStream = true
			returnValueText = "Void"
			if msgT := streamMsgType(returnType); msgT != nil && msgT.Kind() != reflect.Interface {
				t := ctx.typeToTemplateType(msgT)
				if !strings.Contains(t, "[]") && strings.Contains(t, "[") {
					genericTypeText = getGenericTypeName(t) + parseGenericTypeParams(t)
				} else {
					genericTypeText = t
				}
				returnValueText = genericTypeText
				ctx.genReturnTypes(msgT)
			} else {
				// Stream[any]：消息类型由运行期决定，客户端通道给 any
				genericTypeText = "any"
			}
		} else {
			t := ctx.typeToTemplateType(returnType)
			if !strings.Contains(t, "[]") && strings.Contains(t, "[") {
				returnValueText = getGenericTypeName(t) + parseGenericTypeParams(t)
			} else {
				returnValueText = t
			}
			genericTypeText = returnValueText
			ctx.genReturnTypes(returnType)
			returnValueText = "Result[" + returnValueText + "]"
		}

		if gm.dtoType != nil {
			v := ctx.typeToTemplateType(gm.dtoType)
			if !strings.Contains(v, "[]") && strings.Contains(v, "[") {
				dtoText += "dto " + getGenericTypeName(v) + parseGenericTypeParams(v)
			} else {
				dtoText += "dto " + v
			}
			argsText += ",dto"
			ctx.genStruct(gm.dtoType)
		}

		serviceContext.GenMethodTypeList = append(serviceContext.GenMethodTypeList, &genMethodType{
			MethodName:      gm.name,
			ReturnValueText: returnValueText,
			DtoText:         dtoText,
			ArgsText:        argsText,
			GenericTypeText: genericTypeText,
			IsStream:        gm.isStream,
		})
	}
	ctx.run.write(ctx.template.genServiceTemplate(), camelToSnake(svc.name), serviceContext)
}

// genReturnTypes 递归生成返回类型涉及的 struct/enum 定义
func (ctx GenGo) genReturnTypes(returnType reflect.Type) {
	returnType = genLeafType(returnType)
	if returnType.Kind() == reflect.Struct {
		ctx.genStruct(returnType)
	}
	if returnType.Kind() == reflect.Uint8 && (returnType.Implements(displayEnumType) || returnType.Implements(enumType)) {
		ctx.getEnum(returnType)
	}
}

func (ctx GenGo) genDefaultService() {
	ctx.run = newGenRun(ctx.getName())
	f := GetFun()
	genContext := genType{GenServiceList: []*genServiceType{}}

	for _, svc := range f.serviceGroups() {
		serviceContext := &genServiceType{
			ServiceName:       svc.name,
			GenMethodTypeList: []*genMethodType{},
		}
		genContext.GenServiceList = append(genContext.GenServiceList, serviceContext)
		ctx.genService(svc, serviceContext)
	}
	ctx.run.write(ctx.template.genDefaultServiceTemplate(), "fun", genContext)
}

func (ctx GenGo) genStruct(t reflect.Type) *genImportType {
	if known := ctx.run.types[t]; known != nil {
		return known
	}
	imp := &genImportType{}
	ctx.run.types[t] = imp
	var structTemplate genClassType
	if !strings.Contains(t.String(), "[]") && strings.Contains(t.String(), "[") {
		structTemplate = genClassType{
			Name: getGenericTypeName(t.Name()) + parseGenericTypeParams(t.Name()),
		}
	} else {
		structTemplate = genClassType{
			Name: t.Name(),
		}
	}

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		fieldType := field.Type
		jsType := ctx.typeToTemplateType(fieldType)
		name := field.Name
		tag := "`json:\"" + firstLetterToLower(name) + "\"`"
		if !strings.Contains(jsType, "[]") && strings.Contains(jsType, "[") {
			structTemplate.GenClassFieldType = append(structTemplate.GenClassFieldType, &genClassFieldType{
				Name: name,
				Type: getGenericTypeName(jsType) + parseGenericTypeParams(jsType),
				Tag:  tag,
			})
		} else {
			structTemplate.GenClassFieldType = append(structTemplate.GenClassFieldType, &genClassFieldType{
				Name: name,
				Type: jsType,
				Tag:  tag,
			})
		}

		ctx.genReturnTypes(fieldType)
	}

	ctx.run.write(ctx.template.genStructTemplate(), camelToSnake(structTemplate.Name), structTemplate)
	return imp
}

func (ctx GenGo) getEnum(t reflect.Type) *genImportType {
	if known := ctx.run.types[t]; known != nil {
		return known
	}
	imp := &genImportType{}
	ctx.run.types[t] = imp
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
	enumTemplate.Name = t.Name()

	ctx.run.write(ctx.template.genEnumTemplate(), camelToSnake(t.Name()), enumTemplate)
	return imp
}

func (ctx GenGo) getName() string {
	return "go"
}
