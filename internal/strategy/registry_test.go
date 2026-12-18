package strategy

import "testing"

func TestByName(t *testing.T) {
	for _, name := range Names() {
		s, err := ByName(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if s.Name() != name {
			t.Fatalf("ByName(%q) вернула стратегию %q", name, s.Name())
		}
	}
}

func TestByNameUnknown(t *testing.T) {
	if _, err := ByName("random"); err == nil {
		t.Fatal("ожидалась ошибка для неизвестной стратегии")
	}
}

func TestNamesSorted(t *testing.T) {
	got := Names()
	want := []string{NameCheapest, NameExpectedCost}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v, ожидалось %v", got, want)
		}
	}
}
