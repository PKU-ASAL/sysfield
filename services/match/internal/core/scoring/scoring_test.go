package scoring

import "testing"

func TestLockedDynamicOnlyAffectsFutureSolves(t *testing.T) {
	rule := LockedDynamic{Minimum: 10, Decay: 20}
	for prior, want := range map[int]int{0: 100, 1: 80, 2: 60, 10: 10} {
		got, err := rule.Award(100, prior)
		if err != nil || got.Score != want {
			t.Fatalf("prior %d: got %#v err %v", prior, got, err)
		}
	}
}
func TestFixedIsStable(t *testing.T) {
	for i := 0; i < 3; i++ {
		got, _ := (Fixed{}).Award(100, i)
		if got.Score != 100 {
			t.Fatal(got.Score)
		}
	}
}

func TestExponentialPolicy(t *testing.T) {
	p := Policy{Mode: "locked_exponential", MinimumPercent: 90, HalfLifeTeams: 5}
	for n, want := range map[int]int{0: 100, 5: 95, 10: 93, 1000: 90} {
		got, err := p.Award(100, n)
		if err != nil || got.Score != want {
			t.Fatalf("n=%d got=%v err=%v", n, got, err)
		}
	}
	for _, bad := range []Policy{{Mode: "unknown"}, {Mode: "locked_exponential", MinimumPercent: 101, HalfLifeTeams: 5}, {Mode: "locked_exponential", MinimumPercent: 90}, {Mode: "fixed", MinimumPercent: 90}} {
		if _, err := bad.Normalize(); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
