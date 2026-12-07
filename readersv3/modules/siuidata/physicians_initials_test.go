package siuidata

import (
	"strings"
	"testing"
)

func TestSingleCharacterSearchChips(t *testing.T) {
	for _, initial := range []string{"v", "Ș", "1", "A01.1", "%", "_"} {
		f := queryFilters{"qAll": {"vladica", initial}}
		args := []any{}
		where := []string{}
		if err := f.searchClauses(&args, &where, "name"); err != nil {
			t.Fatal(err)
		}
		if len(args) != 2 || args[0] != likePattern("vladica") || args[1] != likePattern(initial) || len(where) != 1 || !strings.Contains(where[0], " AND ") {
			t.Fatalf("chips lost: %v %v", args, where)
		}
	}
	args := []any{}
	where := []string{}
	if (queryFilters{"qAll": {"v"}}).searchClauses(&args, &where, "name") != nil {
		t.Fatal("single-character catalogue search rejected")
	}
}
