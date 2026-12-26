package billing

import "testing"

func TestCalculateDefaultFormulaWholeLMT(t *testing.T) {
	f := DefaultFormula()
	payers := []string{"a", "b", "c", "d", "e"}
	usage := map[string]Usage{
		"a": {Profiles: map[string]int64{"p1": 25, "p2": 25, "p3": 25, "p4": 25}},
		"b": {Profiles: map[string]int64{"p1": 25, "p2": 25}},
		"c": {Profiles: map[string]int64{"p1": 33, "p2": 33, "p3": 33, "p4": 33, "p5": 34, "p6": 34}},
		"d": {Profiles: map[string]int64{}},
		"e": {Profiles: map[string]int64{"p1": 50, "p2": 50, "p3": 50}},
	}
	charges, err := Calculate(3000, f, payers, usage)
	if err != nil {
		t.Fatal(err)
	}
	if len(charges) != 5 {
		t.Fatalf("got %d charges", len(charges))
	}
	want := map[string]int64{"a": 1013, "b": 675, "c": 1463, "d": 338, "e": 1013}
	for _, c := range charges {
		if c.MonthlyAmountLMT != want[c.UserID] {
			t.Errorf("%s: got %d want %d", c.UserID, c.MonthlyAmountLMT, want[c.UserID])
		}
	}
	if charges[0].ProfilesWithTraffic != 4 || charges[3].ProfilesWithTraffic != 0 {
		t.Errorf("unexpected profile counts: %+v", charges)
	}
}

func TestCalculateEdgeCases(t *testing.T) {
	f := DefaultFormula()
	// P=0 and T=0 distribute both shares equally, server share too.
	got, err := Calculate(100, f, []string{"a", "b"}, map[string]Usage{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].MonthlyAmountLMT != 75 || got[1].MonthlyAmountLMT != 75 {
		t.Fatalf("edge split: %+v", got)
	}
	// N=0 produces no charges.
	if got, err := Calculate(100, f, nil, nil); err != nil || len(got) != 0 {
		t.Fatalf("N=0: %v %v", got, err)
	}
	// Zero cost produces zero charges.
	got, err = Calculate(0, f, []string{"a"}, map[string]Usage{"a": {Profiles: map[string]int64{"p": 10}}})
	if err != nil || got[0].MonthlyAmountLMT != 0 {
		t.Fatalf("C=0: %v %v", got, err)
	}
}

func TestFormulaValidationAndProjection(t *testing.T) {
	f := DefaultFormula()
	f.ProfileShareBPS = 100
	if err := f.Validate(); err == nil {
		t.Fatal("expected invalid weights")
	}
	f = DefaultFormula()
	f.MarkupBPS = -1
	if err := f.Validate(); err == nil {
		t.Fatal("expected invalid markup")
	}
	u := Usage{Profiles: map[string]int64{"p": 200}}
	p := ProjectUsage(u, 20, 30)
	if p.Profiles["p"] != 300 {
		t.Fatalf("projection got %d", p.Profiles["p"])
	}
}
