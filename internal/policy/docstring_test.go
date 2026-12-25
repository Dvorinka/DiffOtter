package policy

import (
	"strings"
	"testing"
)

func TestParseDocstringsPolicy(t *testing.T) {
	p, err := Parse([]byte(`{"schemaVersion":1}`))
	if err != nil || p.Docstrings != nil {
		t.Fatalf("default docstrings = %+v err=%v", p, err)
	}
	enabled, err := Parse([]byte(`{"schemaVersion":1,"docstrings":{"enabled":true}}`))
	if err != nil || enabled.Docstrings == nil || !enabled.Docstrings.Enabled {
		t.Fatalf("enabled docstrings = %+v err=%v", enabled, err)
	}
	disabled, err := Parse([]byte(`{"schemaVersion":1,"docstrings":{"enabled":false}}`))
	if err != nil || disabled.Docstrings == nil || disabled.Docstrings.Enabled {
		t.Fatalf("disabled docstrings = %+v err=%v", disabled, err)
	}
	if _, err := Parse([]byte(`{"schemaVersion":1,"docstrings":{"enabled":true,"apply":true}}`)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown docstrings key error = %v", err)
	}
}
