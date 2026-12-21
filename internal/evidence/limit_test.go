package evidence

import (
	"strings"
	"testing"
)

func TestAnswersAreLimitedInSize(t *testing.T) {
	in := &incident{issued: map[string]string{}}
	lines := make([]string, 500)
	for i := range lines {
		lines[i] = strings.Repeat("é", 1000) + string(rune('a'+i%26))
	}
	r := in.result("x", lines, len(lines), "narrow it")
	if n := size(r); n > maxTotal+maxLine || r.Hint == "" || r.Total != 500 {
		t.Errorf("size=%d hint=%q total=%d", n, r.Hint, r.Total)
	}
}

func size(r Result) (n int) {
	for _, i := range r.Items {
		n += len(i.Text)
	}
	return n
}
