package parser

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLeadingZeroIntegersReadAsDecimal(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want int64
	}{
		{"01234", 1234},
		{"-010", -10},
		{"0x1F", 31},
		{"0o17", 15},
		{"1_000", 1000},
		{"0", 0},
	} {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(tc.src), &doc); err != nil {
			t.Fatal(err)
		}
		n := doc.Content[0]
		if got := scalarToAny(n); got != tc.want {
			t.Errorf("scalarToAny(%s) = %v, want %d", tc.src, got, tc.want)
		}
		if got := scalarInt(n); got != int(tc.want) {
			t.Errorf("scalarInt(%s) = %d, want %d", tc.src, got, tc.want)
		}
		if got := scalarFloat(n); got != float64(tc.want) {
			t.Errorf("scalarFloat(%s) = %v, want %d", tc.src, got, tc.want)
		}
	}
}
