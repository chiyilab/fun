// 文本处理辅助方法

package fun

import (
	"unicode"
	"unicode/utf8"
)

// 首字母转大写
func firstLetterToUpper(s string) string { return firstLetterCase(s, unicode.ToUpper) }

// 首字母转小写
func firstLetterToLower(s string) string { return firstLetterCase(s, unicode.ToLower) }

func firstLetterCase(s string, changeCase func(rune) rune) string {
	if s == "" {
		return s
	}
	first, width := utf8.DecodeRuneInString(s)
	rest := s[width:]
	changed := changeCase(first)
	// 兼容旧实现：无效 UTF-8 的每个非法字节仍替换为 U+FFFD。
	if !utf8.ValidString(rest) {
		rest = string([]rune(rest))
		return string(changed) + rest
	}
	if changed == first && (first != utf8.RuneError || width != 1) {
		return s
	}
	return string(changed) + rest
}
