package jdb

import "testing"

func TestParseLocals(t *testing.T) {
	out := `Method arguments:
  args = "[Ljava.lang.String;@4eec7777"
Local variables:
  sum = 0
  i = 1
  obj = null
  name = "hello"
`
	vars := ParseLocals(out)
	if len(vars) != 5 {
		t.Fatalf("expected 5 variables, got %d: %+v", len(vars), vars)
	}
	if vars[0].Name != "args" || vars[0].Kind != "arg" {
		t.Fatalf("first var wrong: %+v", vars[0])
	}
	if vars[1].Name != "sum" || vars[1].Value != "0" || vars[1].Kind != "local" {
		t.Fatalf("sum wrong: %+v", vars[1])
	}
	if vars[4].Value != `"hello"` {
		t.Fatalf("name value wrong: %+v", vars[4])
	}
}
