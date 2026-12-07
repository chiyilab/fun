package fun

import (
	"testing"
	"unicode"
)

func TestFirstLetterCase(t *testing.T) {
	for _, input := range []string{"", "ServiceName", "serviceName", "1ABC", "éClair", "Éclair", "Ⱥbc", "中文ABC", "\uFFFDabc", "\xffABC", "A\xff\xfeZ"} {
		for _, tc := range []struct {
			name string
			got  func(string) string
			want func(rune) rune
		}{
			{"upper", firstLetterToUpper, unicode.ToUpper},
			{"lower", firstLetterToLower, unicode.ToLower},
		} {
			runes := []rune(input)
			if len(runes) > 0 {
				runes[0] = tc.want(runes[0])
			}
			if got, want := tc.got(input), string(runes); got != want {
				t.Errorf("%s(%q) = %q, want %q", tc.name, input, got, want)
			}
		}
	}
}
