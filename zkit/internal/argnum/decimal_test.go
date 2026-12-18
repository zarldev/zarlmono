package argnum_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zkit/internal/argnum"
)

func TestDecimalEquality(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, a, b string
		equal      bool
	}{
		{"zero", "-0.00e-999999999999999999999", "0", true},
		{"adjacent", "9007199254740992", "9007199254740993", false},
		{"opposite signs", "42", "-42", false},
		{"huge exponent", "10e999999999999999999999", "1e1000000000000000000000", true},
		{"tiny fraction", "1e-999999999999999999999", "0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a, okA := argnum.Parse(tc.a)
			b, okB := argnum.Parse(tc.b)
			if !okA || !okB || a.Equal(b) != tc.equal {
				t.Fatalf("comparing %s and %s, want equal=%t", tc.a, tc.b, tc.equal)
			}
		})
	}
}
