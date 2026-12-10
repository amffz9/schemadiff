package sqlscript

import (
	"strings"
	"testing"
)

func TestScript(t *testing.T) {
	var s Script
	s.Statement("ALTER TABLE %s ADD %s", "T", "c int")
	s.Blank()
	s.Comment("note")
	s.Manual("T", "column %s: %s", "c", "it's 100%")
	s.Raw("GO\n")
	s.Warn("T", "column %s", "c")
	text, warnings := s.Result()
	want := "ALTER TABLE T ADD c int;\n\n-- note\n-- manual: T: column c: it's 100%\nGO\n"
	if text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
	if strings.Join(warnings, "|") != "T: column c" {
		t.Errorf("warnings = %q", warnings)
	}
}

func TestWords(t *testing.T) {
	got := Words("CREATE", If(false, "UNIQUE"), "INDEX", "", "i", If(true, "ON T"))
	if got != "CREATE INDEX i ON T" {
		t.Errorf("Words = %q", got)
	}
	if got := List([]string{"a", "b"}, func(n string) string { return "[" + n + "]" }); got != "([a], [b])" {
		t.Errorf("List = %q", got)
	}
	if got := String("it's"); got != "it''s" {
		t.Errorf("String = %q", got)
	}
}
