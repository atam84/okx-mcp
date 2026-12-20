package mcpserver

import (
	"strings"
	"testing"
)

func TestSkillsCatalog(t *testing.T) {
	cs := connect(t, newFake(), Options{})
	list, msg := call[skillList](t, cs, "list_skills", map[string]any{})
	if msg != "" || list.Configured || len(list.Skills) != 13 {
		t.Fatal(msg, len(list.Skills))
	}
	seen := map[string]bool{}
	for _, s := range list.Skills {
		if seen[s.Name] || s.Output == "" || len(s.Example) == 0 || s.Inputs == "" {
			t.Fatal(s)
		}
		seen[s.Name] = true
	}
	for name, want := range map[string]string{"../../test": "unknown skill", "position-sizer": "execution is off"} {
		if _, msg := call[skillOutput](t, cs, "run_skill", map[string]any{"name": name, "data": map[string]any{}}); !strings.Contains(msg, want) {
			t.Fatal(msg)
		}
	}
}
