package forward

import "testing"

func TestParseRules(t *testing.T) {
	rules, err := ParseRules("15432->100.64.0.10:5432, 127.0.0.1:8888->myhost.ts.net:80; :9000->10.0.0.5:9000")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(rules) != 3 {
		t.Fatalf("expected 3 rules, got %d", len(rules))
	}
	if rules[0].Listen != "0.0.0.0:15432" || rules[0].Target != "100.64.0.10:5432" {
		t.Fatalf("unexpected rule 0: %+v", rules[0])
	}
	if rules[1].Listen != "127.0.0.1:8888" || rules[1].Target != "myhost.ts.net:80" {
		t.Fatalf("unexpected rule 1: %+v", rules[1])
	}
	if rules[2].Listen != "0.0.0.0:9000" || rules[2].Target != "10.0.0.5:9000" {
		t.Fatalf("unexpected rule 2: %+v", rules[2])
	}

	if _, err := ParseRules("badrule"); err == nil {
		t.Fatalf("expected error for invalid rule")
	}
}
