package main

import (
	"reflect"
	"sort"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

func names(s *source) []string {
	var n []string
	for name := range s.dbs {
		n = append(n, name)
	}
	sort.Strings(n)
	return n
}

func TestNarrow(t *testing.T) {
	mk := func(written bool, dbs ...string) *source {
		s := &source{dbs: map[string]model.Database{}, written: written}
		for _, d := range dbs {
			s.dbs[d] = model.Database{Name: d}
		}
		return s
	}
	a, b := mk(false, "Sales", "Inventory"), mk(false, "Sales", "Inventory")
	narrow([]string{"Sales"}, a, b)
	if !reflect.DeepEqual(names(a), []string{"Sales"}) || !reflect.DeepEqual(names(b), []string{"Sales"}) {
		t.Errorf("--db Sales: %v, %v", names(a), names(b))
	}
	a, b = mk(true, "Sales"), mk(false, "Sales", "Inventory")
	narrow(nil, a, b)
	if !reflect.DeepEqual(names(b), []string{"Sales"}) {
		t.Errorf("written schema: %v", names(b))
	}
	a, b = mk(false, "Sales"), mk(false, "Sales", "Inventory")
	narrow(nil, a, b)
	if len(names(b)) != 2 {
		t.Errorf("two snapshots: %v", names(b))
	}
}
