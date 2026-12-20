package version

import "testing"

func TestParseRejects(t *testing.T) {
	for _, s := range []string{"", "1", "1.2.3.4", "a.b", "1234.0", "1.123456", "1..2", "-1.2"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) accepted", s)
		}
	}
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.0.680", "0.0.681", -1},
		{"0.0.681", "0.0.680", 1},
		{"1.2", "1.2.0", 0},
		{"0_0_9", "0.0.10", -1}, // numeric, not lexical
		{"2.0", "1.99.99", 1},
	}
	for _, c := range cases {
		if got := MustParse(c.a).Compare(MustParse(c.b)); got != c.want {
			t.Errorf("Compare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestNextAndNames(t *testing.T) {
	v := MustParse("0.0.680")
	if got := v.Next().String(); got != "0.0.681" {
		t.Errorf("Next = %s", got)
	}
	if v.String() != "0.0.680" {
		t.Errorf("Next mutated its receiver: %s", v)
	}
	if got := MustParse("0.0.681").MarkerTable(); got != "SCHEMA_VERSION__0_0_681" {
		t.Errorf("MarkerTable = %s", got)
	}
}
